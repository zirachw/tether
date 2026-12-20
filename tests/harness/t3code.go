package harness

import (
	"context"
	"database/sql"
	"testing"

	"github.com/zirachw/tether/internal/aggregators/t3code"
	"github.com/zirachw/tether/internal/sessions"
	"github.com/zirachw/tether/internal/sqlite"
	"github.com/zirachw/tether/internal/system"
)

type (
	T3SyncAction = t3code.Action
)

func SyncT3Code(
	ctx context.Context,
	p Paths,
	sys system.Adapter,
	cfg TetherConfig,
	preview bool,
	approved map[string]bool,
) ([]T3SyncAction, error) {
	return sessions.SyncT3Code(ctx, p, sys, cfg, preview, nil, nil, approved, nil)
}

func CreateT3DB(t *testing.T, dbPath string, projectID string, workspaceRoot string) {
	t.Helper()

	db, err := sqlite.OpenRW(dbPath)
	if err != nil {
		t.Fatalf("open t3 db: %v", err)
	}

	defer func() { _ = db.Close() }()

	stmts := []string{
		"CREATE TABLE projection_projects (project_id TEXT PRIMARY KEY," +
			" workspace_root TEXT, deleted_at TEXT)",
		"CREATE TABLE orchestration_v2_events (sequence INTEGER PRIMARY KEY AUTOINCREMENT," +
			" event_id TEXT UNIQUE, command_id TEXT, thread_id TEXT, run_id TEXT," +
			" node_id TEXT, provider TEXT, raw_event_id TEXT, event_type TEXT," +
			" occurred_at TEXT, payload_json TEXT, driver TEXT, provider_instance_id TEXT)",
		"CREATE TABLE orchestration_v2_projection_threads (thread_id TEXT PRIMARY KEY," +
			" project_id TEXT, title TEXT, default_provider TEXT, provider_instance_id TEXT," +
			" runtime_mode TEXT, interaction_mode TEXT, active_provider_thread_id TEXT," +
			" created_at TEXT, updated_at TEXT, archived_at TEXT, deleted_at TEXT," +
			" payload_json TEXT)",
		"CREATE TABLE orchestration_v2_projection_messages (message_id TEXT PRIMARY KEY," +
			" thread_id TEXT, run_id TEXT, node_id TEXT, role TEXT, streaming INTEGER," +
			" created_at TEXT, updated_at TEXT, payload_json TEXT, search_text TEXT)",
		"CREATE TABLE orchestration_v2_projection_turn_items (turn_item_id TEXT PRIMARY KEY," +
			" thread_id TEXT, run_id TEXT, node_id TEXT, provider_thread_id TEXT," +
			" provider_turn_id TEXT, parent_item_id TEXT, ordinal INTEGER, type TEXT," +
			" status TEXT, updated_at TEXT, payload_json TEXT, inline_work_output INTEGER)",
		"CREATE TABLE orchestration_v2_turn_item_positions (thread_id TEXT, turn_item_id TEXT," +
			" ordinal INTEGER, PRIMARY KEY (thread_id, turn_item_id))",
		"CREATE TABLE orchestration_v2_projection_provider_threads (" +
			" provider_thread_id TEXT PRIMARY KEY, thread_id TEXT, owner_node_id TEXT," +
			" provider TEXT, driver TEXT, provider_instance_id TEXT, provider_session_id TEXT," +
			" status TEXT, first_run_ordinal INTEGER, last_run_ordinal INTEGER," +
			" updated_at TEXT, payload_json TEXT)",
		"CREATE TABLE orchestration_v2_projection_metadata (projection_name TEXT PRIMARY KEY," +
			" schema_version INTEGER, last_sequence INTEGER, updated_at TEXT)",
		"CREATE TABLE provider_session_runtime (thread_id TEXT PRIMARY KEY," +
			" provider_name TEXT, adapter_key TEXT, runtime_mode TEXT, status TEXT," +
			" last_seen_at TEXT, resume_cursor_json TEXT, runtime_payload_json TEXT," +
			" provider_instance_id TEXT)",
	}

	ctx := context.Background()
	for _, stmt := range stmts {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("exec schema: %v", err)
		}
	}

	if projectID != "" {
		_, err := db.ExecContext(
			ctx,
			"INSERT INTO projection_projects (project_id, workspace_root, deleted_at)"+
				" VALUES (?, ?, NULL)",
			projectID, workspaceRoot,
		)
		if err != nil {
			t.Fatalf("insert project: %v", err)
		}
	}
}

func QueryT3Threads(t *testing.T, dbPath string) map[string]map[string]any {
	t.Helper()

	db, err := sqlite.OpenRO(dbPath)
	if err != nil {
		t.Fatalf("open t3 ro: %v", err)
	}

	defer func() { _ = db.Close() }()

	rows, err := db.QueryContext(
		context.Background(),
		"SELECT thread_id, title, archived_at, deleted_at, payload_json"+
			" FROM orchestration_v2_projection_threads",
	)
	if err != nil {
		t.Fatalf("query threads: %v", err)
	}

	defer func() { _ = rows.Close() }()

	out := map[string]map[string]any{}

	for rows.Next() {
		var (
			tid, title, payload string
			arch, del           sql.NullString
		)

		if err := rows.Scan(&tid, &title, &arch, &del, &payload); err != nil {
			t.Fatalf("scan thread: %v", err)
		}

		out[tid] = map[string]any{
			"title":      title,
			"archivedAt": arch.String,
			"deletedAt":  del.String,
			"payload":    payload,
		}
	}

	return out
}

func QueryT3MessageCount(t *testing.T, dbPath string, threadID string) int {
	t.Helper()

	db, err := sqlite.OpenRO(dbPath)
	if err != nil {
		t.Fatalf("open t3 ro: %v", err)
	}

	defer func() { _ = db.Close() }()

	var count int

	err = db.QueryRowContext(
		context.Background(),
		"SELECT COUNT(*) FROM orchestration_v2_projection_messages WHERE thread_id = ?",
		threadID,
	).Scan(&count)
	if err != nil {
		t.Fatalf("count messages: %v", err)
	}

	return count
}
