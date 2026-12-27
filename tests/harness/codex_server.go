package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zirachw/tether/internal/sqlite"
)

type codexImport struct {
	ThreadID string `json:"imported_thread_id"`
	Source   string `json:"source_path"`
	Folder   string `json:"folder"`
}

type codexRequest struct {
	ID     int    `json:"id"`
	Method string `json:"method"`
	Params struct {
		ThreadID string `json:"threadId"`
		Name     string `json:"name"`
		Items    []struct {
			Details struct {
				Sessions []struct {
					Path string `json:"path"`
					CWD  string `json:"cwd"`
				} `json:"sessions"`
			} `json:"details"`
		} `json:"migrationItems"`
	} `json:"params"`
}

const (
	codexServerEnv = "TETHER_TEST_CODEX_SERVER"
	codexImportDay = "2026-12-30T09:00:00.000Z"
)

// The test binary itself stands in for Codex, so the test named here has to call RunCodexServer.
// It starts in the folder of the caller and takes that as the home of Codex.
func UseCodexServer(t *testing.T, p Paths, testName string) func(string) []string {
	t.Helper()
	t.Setenv(codexServerEnv, "1")
	WriteFile(t, filepath.Join(p.CodexHome, "config.toml"), "")
	t.Chdir(p.CodexHome)

	return func(string) []string { return []string{os.Args[0], "-test.run=^" + testName + "$"} }
}

func RefuseInCodex(t *testing.T, p Paths, method string, refuse bool) {
	t.Helper()

	marker := filepath.Join(p.CodexHome, "refuse-"+filepath.Base(method))
	if refuse {
		WriteFile(t, marker, "")
	} else if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
}

func RunCodexServer(t *testing.T) {
	t.Helper()

	if os.Getenv(codexServerEnv) == "" {
		t.Skip("runs only as stand-in for Codex")
	}

	scanner := bufio.NewScanner(os.Stdin)

	for scanner.Scan() {
		var req codexRequest
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil || req.ID == 0 {
			continue
		}

		if _, err := os.Stat("refuse-" + filepath.Base(req.Method)); err == nil {
			answerCodex(map[string]any{"id": req.ID, "error": map[string]any{"message": "refused"}})

			continue
		}

		changeCodexThread(t, req)

		answerCodex(map[string]any{"id": req.ID, "result": map[string]any{}})

		if req.Method == "externalAgentConfig/import" {
			importIntoCodex(t, req)
		}
	}
}

func importIntoCodex(t *testing.T, req codexRequest) {
	t.Helper()

	const ledger = "external_agent_session_imports.json"

	var done struct {
		Records []codexImport `json:"records"`
	}

	if raw, err := os.ReadFile(ledger); err == nil {
		_ = json.Unmarshal(raw, &done)
	}

	successes := []map[string]any{}

	for _, item := range req.Params.Items[0].Details.Sessions {
		var known *codexImport

		for i := range done.Records {
			if done.Records[i].Source == item.Path {
				known = &done.Records[i]
			}
		}

		if known == nil {
			id := fmt.Sprintf("copy-%d", len(done.Records)+1)
			done.Records = append(done.Records, codexImport{id, item.Path, item.CWD})
			known = &done.Records[len(done.Records)-1]

			addCodexThread(t, id, item.CWD)
		} else if _, err := os.Stat(codexRolloutFile(known.ThreadID)); err != nil {
			// Codex imports nothing into a deleted or an archived chat
			continue
		}

		if !appendCodexTurns(t, known, claudeTurns(t, item.Path)) {
			continue
		}

		successes = append(successes, map[string]any{"source": item.Path, "target": known.ThreadID})
	}

	raw, _ := json.Marshal(done)
	WriteFile(t, ledger, string(raw))
	answerCodex(map[string]any{
		"method": "externalAgentConfig/import/completed",
		"params": map[string]any{"itemTypeResults": []map[string]any{{"successes": successes}}},
	})
}

// An import adds only new messages, keeps the first folder, and dates them with the import.
func appendCodexTurns(t *testing.T, known *codexImport, turns [][3]string) bool {
	t.Helper()

	file := codexRolloutFile(known.ThreadID)
	raw, _ := os.ReadFile(file)
	held := strings.Count(string(raw), `"type":"response_item"`)

	if held >= len(turns) {
		return false
	}

	text := string(raw)
	line := func(kind string, payload map[string]any) {
		body, _ := json.Marshal(payload)
		text += fmt.Sprintf(
			`{"timestamp":"%s","type":"%s","payload":%s}`+"\n", codexImportDay, kind, body,
		)
	}

	if text == "" {
		line("session_meta", map[string]any{
			"id": known.ThreadID, "cwd": known.Folder, "timestamp": codexImportDay,
		})
	}

	for _, turn := range turns[held:] {
		if turn[0] == "user" {
			line("event_msg", map[string]any{"type": "task_started"})
		}

		role := map[string]string{"assistant": "agent"}[turn[0]]
		if role == "" {
			role = turn[0]
		}

		line("event_msg", map[string]any{"type": role + "_message", "message": turn[1]})
		line("response_item", map[string]any{
			"type": "message", "role": turn[0],
			"content": []map[string]any{{"type": "output_text", "text": turn[1]}},
		})
	}

	line("event_msg", map[string]any{"type": "agent_message", "message": "imported"})

	home, err := os.OpenRoot(".")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = home.Close() }()

	_ = home.MkdirAll(filepath.Dir(file), 0o750)

	if err := home.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}

	return true
}

func changeCodexThread(t *testing.T, req codexRequest) {
	t.Helper()

	id := req.Params.ThreadID
	open, hidden := codexRolloutFile(id), filepath.Join("archived_sessions", id+".jsonl")

	switch req.Method {
	case "thread/delete":
		_ = os.Remove(open)
		_ = os.Remove(hidden)

		runCodexSQL(t, "DELETE FROM threads WHERE id = ?", id)
	case "thread/name/set":
		runCodexSQL(t, "UPDATE threads SET title = ? WHERE id = ?", req.Params.Name, id)
	case "thread/archive":
		_ = os.MkdirAll("archived_sessions", 0o750)

		moveCodexThread(t, id, open, hidden, 1)
	case "thread/unarchive":
		moveCodexThread(t, id, hidden, open, 0)
	}
}

func moveCodexThread(t *testing.T, id string, from string, to string, archived int) {
	t.Helper()

	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}

	full, _ := filepath.Abs(to)
	runCodexSQL(
		t, "UPDATE threads SET archived = ?, rollout_path = ? WHERE id = ?", archived, full, id,
	)
}

func ArchiveCodexChat(t *testing.T, p Paths, id string, folder string, title string) {
	t.Helper()
	t.Chdir(p.CodexHome)
	addCodexThread(t, id, folder)
	runCodexSQL(t, "UPDATE threads SET title = ?, archived = 1 WHERE id = ?", title, id)
}

func addCodexThread(t *testing.T, id string, folder string) {
	t.Helper()

	full, _ := filepath.Abs(codexRolloutFile(id))

	runCodexSQL(t, "CREATE TABLE IF NOT EXISTS threads (id TEXT PRIMARY KEY, rollout_path TEXT,"+
		" cwd TEXT, title TEXT, archived INTEGER, created_at INTEGER, updated_at INTEGER)")
	runCodexSQL(t, "INSERT INTO threads VALUES (?, ?, ?, '', 0, 0, 0)", id, full, folder)
}

func runCodexSQL(t *testing.T, query string, args ...any) {
	t.Helper()

	db, err := sqlite.OpenRW("state_5.sqlite")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	if _, err := db.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func claudeTurns(t *testing.T, file string) [][3]string {
	t.Helper()

	source, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = source.Close() }()

	var turns [][3]string

	scanner := bufio.NewScanner(source)
	for scanner.Scan() {
		var rec struct {
			Type      string `json:"type"`
			Timestamp string `json:"timestamp"`
			Message   struct {
				Content any `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(scanner.Bytes(), &rec) != nil || rec.Message.Content == nil {
			continue
		}

		text, isText := rec.Message.Content.(string)
		if blocks, ok := rec.Message.Content.([]any); ok && !isText {
			block, _ := blocks[0].(map[string]any)
			text, _ = block["text"].(string)
		}

		turns = append(turns, [3]string{rec.Type, text, rec.Timestamp})
	}

	return turns
}

func codexRolloutFile(threadID string) string {
	return filepath.Join("sessions", "2026", "12", threadID+".jsonl")
}

func answerCodex(message map[string]any) {
	raw, _ := json.Marshal(message)
	fmt.Println(string(raw))
}
