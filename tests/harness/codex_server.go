package harness

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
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

const codexServerEnv = "TETHER_TEST_CODEX_SERVER"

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

		if req.Method == "thread/delete" {
			_ = os.Remove(codexRolloutFile(req.Params.ThreadID))
		}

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
		} else if _, err := os.Stat(codexRolloutFile(known.ThreadID)); err != nil {
			// Codex does not import a chat again that was deleted
			continue
		}

		// An update keeps the folder of the first import
		turns := claudeTurns(t, item.Path)
		WriteCodexRollout(t, "sessions", known.ThreadID, known.Folder, turns)

		successes = append(successes, map[string]any{"source": item.Path, "target": known.ThreadID})
	}

	raw, _ := json.Marshal(done)
	WriteFile(t, ledger, string(raw))
	answerCodex(map[string]any{
		"method": "externalAgentConfig/import/completed",
		"params": map[string]any{"itemTypeResults": []map[string]any{{"successes": successes}}},
	})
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
