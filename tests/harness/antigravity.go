package harness

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/zirachw/tether/internal/harnesses"
)

type (
	AgySyncAction = harnesses.AntigravitySyncAction
)

func SyncAgyRoots(
	ctx context.Context,
	roots []string,
	backupRoot string,
	preview bool,
	stateDir string,
	approved map[string]bool,
) ([]AgySyncAction, error) {
	return harnesses.SyncAntigravityRoots(ctx, roots, backupRoot, preview, stateDir, approved)
}

func CreateAgyRoot(
	t *testing.T,
	rootDir string,
	cid string,
	title string,
	steps int,
	modTime string,
	cwd string,
) {
	t.Helper()

	sumDB := filepath.Join(rootDir, "conversation_summaries.db")
	ExecSQL(
		t, sumDB,
		"CREATE TABLE IF NOT EXISTS conversation_summaries ("+
			" conversation_id TEXT PRIMARY KEY, title TEXT, step_count INTEGER,"+
			" last_modified_time TEXT, workspace_uris TEXT, app_data_dir TEXT)",
	)

	if cid == "" {
		return
	}

	uris, _ := json.Marshal([]string{cwd})
	ExecSQL(
		t, sumDB,
		"INSERT OR REPLACE INTO conversation_summaries VALUES (?, ?, ?, ?, ?, ?)",
		cid, title, steps, modTime, string(uris), filepath.Base(rootDir),
	)

	convDB := filepath.Join(rootDir, "conversations", cid+".db")
	ExecSQL(t, convDB, "CREATE TABLE IF NOT EXISTS steps (idx INTEGER PRIMARY KEY, body TEXT)")
	ExecSQL(t, convDB, "INSERT OR REPLACE INTO steps VALUES (?, ?)", steps, title)
}

func WriteAgyTranscript(t *testing.T, rootDir string, cid string, lines ...string) {
	t.Helper()

	WriteFile(t, filepath.Join(
		rootDir, "brain", cid, ".system_generated", "logs", "transcript.jsonl",
	), Dedent(lines...))
}

func ContinueAgyChat(t *testing.T, rootDir string, cid string, step int, text string) {
	t.Helper()

	line, _ := json.Marshal(map[string]any{
		"step_index": step, "type": "USER_INPUT",
		"created_at": "2026-12-19T12:00:00Z", "content": text,
	})
	WriteFile(t, filepath.Join(
		rootDir, "brain", cid, ".system_generated", "logs", "transcript.jsonl",
	), Dedent(string(line)))
}
