package harness

import (
	"encoding/json"
	"testing"
)

func CreateOpenCodeDB(
	t *testing.T,
	dbPath string,
	sid string,
	cwd string,
	title string,
	userText string,
	assistantText string,
) {
	t.Helper()

	ExecSQL(
		t, dbPath,
		"CREATE TABLE IF NOT EXISTS session_v2 (id TEXT PRIMARY KEY, parent_id TEXT,"+
			" fork_session_id TEXT, directory TEXT, title TEXT, model TEXT,"+
			" time_created INTEGER, time_updated INTEGER, time_archived INTEGER)",
	)
	ExecSQL(
		t, dbPath,
		"CREATE TABLE IF NOT EXISTS session_message (id TEXT PRIMARY KEY, session_id TEXT,"+
			" seq INTEGER, type TEXT, time_created INTEGER, data TEXT)",
	)
	ExecSQL(
		t, dbPath,
		"CREATE TABLE IF NOT EXISTS session_part (id TEXT PRIMARY KEY, message_id TEXT,"+
			" ordinal INTEGER, type TEXT, data TEXT)",
	)

	if sid == "" {
		return
	}

	ts := int64(1797600000000)
	ExecSQL(
		t, dbPath,
		"INSERT INTO session_v2 VALUES (?, NULL, NULL, ?, ?, 'claude-opus-5-5', ?, ?, NULL)",
		sid, cwd, title, ts, ts+1000,
	)

	uData, _ := json.Marshal(map[string]any{
		"content": []map[string]any{{"type": "text", "text": userText}},
	})
	aData, _ := json.Marshal(map[string]any{
		"content": []map[string]any{{"type": "text", "text": assistantText}},
	})

	ExecSQL(t, dbPath, "INSERT INTO session_message VALUES (?, ?, 1, 'user', ?, ?)",
		sid+"-u", sid, ts, string(uData))
	ExecSQL(t, dbPath, "INSERT INTO session_message VALUES (?, ?, 2, 'assistant', ?, ?)",
		sid+"-a", sid, ts+1000, string(aData))
}
