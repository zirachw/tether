package t3code

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/zirachw/tether/internal/harnesses"
	"github.com/zirachw/tether/internal/sqlite"
	"github.com/zirachw/tether/internal/system"
)

const projectionStep = 2000

func projectUnprojectedEvents(ctx context.Context, db *sql.DB) (int, error) {
	var lastSeq int

	_ = db.QueryRowContext(
		ctx,
		"SELECT last_sequence FROM orchestration_v2_projection_metadata"+
			" WHERE projection_name = 'thread-projections'",
	).Scan(&lastSeq)

	events, err := loadPendingEvents(ctx, db, lastSeq)
	if err != nil || len(events) == 0 {
		return 0, err
	}

	tables, err := sqlite.TableNames(ctx, db)
	if err != nil {
		return 0, err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}

	defer func() { _ = tx.Rollback() }()

	touched := map[string]bool{}

	for i, ev := range events {
		if i%projectionStep == 0 {
			system.Progress(ctx, "T3 Code: filling its list, %d of %d entries", i, len(events))
		}

		if err := applyEventProjection(ctx, tx, ev, touched); err != nil {
			return 0, err
		}
	}

	system.Progress(ctx, "T3 Code: saving its list")

	if err := refreshOptionalCounts(ctx, tx, touched, tables); err != nil {
		return 0, err
	}

	maxSeq := events[len(events)-1].seq
	if err := updateProjectionCursor(ctx, tx, maxSeq); err != nil {
		return 0, err
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}

	return len(events), nil
}

func loadPendingEvents(
	ctx context.Context,
	db *sql.DB,
	lastSeq int,
) ([]rawEventRow, error) {
	rows, err := db.QueryContext(
		ctx,
		"SELECT sequence, event_type, payload_json FROM orchestration_v2_events"+
			" WHERE sequence > ? ORDER BY sequence ASC",
		lastSeq,
	)
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }()

	var events []rawEventRow

	for rows.Next() {
		var row rawEventRow
		if err := rows.Scan(&row.seq, &row.eventType, &row.payloadJSON); err == nil {
			events = append(events, row)
		}
	}

	return events, rows.Err()
}

func applyEventProjection(
	ctx context.Context,
	tx *sql.Tx,
	ev rawEventRow,
	touched map[string]bool,
) error {
	var payload map[string]any
	if err := json.Unmarshal([]byte(ev.payloadJSON), &payload); err != nil {
		return err
	}

	switch ev.eventType {
	case "thread.created":
		return projectThreadCreated(ctx, tx, payload, ev.payloadJSON, touched)
	case "message.updated":
		return projectMessageUpdated(ctx, tx, payload, ev.payloadJSON, touched)
	case "turn-item.updated":
		return projectTurnItemUpdated(ctx, tx, payload, ev.payloadJSON, touched)
	case "provider-thread.updated":
		return projectProviderThreadUpdated(ctx, tx, payload, ev.payloadJSON)
	default:
		return nil
	}
}

func projectThreadCreated(
	ctx context.Context,
	tx *sql.Tx,
	p map[string]any,
	payloadJSON string,
	touched map[string]bool,
) error {
	id, _ := p["id"].(string)
	touched[id] = true

	_, err := tx.ExecContext(
		ctx,
		"INSERT INTO orchestration_v2_projection_threads ("+
			" thread_id, project_id, title, default_provider, provider_instance_id,"+
			" runtime_mode, interaction_mode, active_provider_thread_id,"+
			" created_at, updated_at, archived_at, deleted_at, payload_json"+
			") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)"+
			" ON CONFLICT(thread_id) DO UPDATE SET"+
			"  title = excluded.title, updated_at = excluded.updated_at,"+
			"  active_provider_thread_id = excluded.active_provider_thread_id,"+
			"  payload_json = excluded.payload_json",
		p["id"], p["projectId"], p["title"], p["providerInstanceId"], p["providerInstanceId"],
		p["runtimeMode"], p["interactionMode"], p["activeProviderThreadId"],
		p["createdAt"], p["updatedAt"], p["archivedAt"], p["deletedAt"], payloadJSON,
	)

	return err
}

func projectMessageUpdated(
	ctx context.Context,
	tx *sql.Tx,
	p map[string]any,
	payloadJSON string,
	touched map[string]bool,
) error {
	tid, _ := p["threadId"].(string)
	touched[tid] = true

	streaming := 0

	var searchText any

	if s, _ := p["streaming"].(bool); s {
		streaming = 1
	} else {
		text, _ := p["text"].(string)
		searchText = text
	}

	_, err := tx.ExecContext(
		ctx,
		"INSERT INTO orchestration_v2_projection_messages ("+
			" message_id, thread_id, run_id, node_id, role, streaming,"+
			" created_at, updated_at, payload_json, search_text"+
			") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)"+
			" ON CONFLICT(message_id) DO UPDATE SET"+
			"  streaming = excluded.streaming, updated_at = excluded.updated_at,"+
			"  payload_json = excluded.payload_json, search_text = excluded.search_text",
		p["id"], p["threadId"], p["runId"], p["nodeId"], p["role"], streaming,
		p["createdAt"], p["updatedAt"], payloadJSON, searchText,
	)

	return err
}

func projectTurnItemUpdated(
	ctx context.Context,
	tx *sql.Tx,
	p map[string]any,
	payloadJSON string,
	touched map[string]bool,
) error {
	tid, _ := p["threadId"].(string)
	touched[tid] = true

	_, err := tx.ExecContext(
		ctx,
		"INSERT INTO orchestration_v2_projection_turn_items ("+
			" turn_item_id, thread_id, run_id, node_id, provider_thread_id,"+
			" provider_turn_id, parent_item_id, ordinal, type, status,"+
			" updated_at, payload_json, inline_work_output"+
			") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)"+
			" ON CONFLICT(turn_item_id) DO UPDATE SET"+
			"  ordinal = excluded.ordinal, status = excluded.status,"+
			"  updated_at = excluded.updated_at, payload_json = excluded.payload_json",
		p["id"], p["threadId"], p["runId"], p["nodeId"], p["providerThreadId"],
		p["providerTurnId"], p["parentItemId"], p["ordinal"], p["type"], p["status"],
		p["updatedAt"], payloadJSON,
	)
	if err != nil {
		return err
	}

	_, err = tx.ExecContext(
		ctx,
		"INSERT OR IGNORE INTO orchestration_v2_turn_item_positions"+
			" (thread_id, turn_item_id, ordinal) VALUES (?, ?, ?)",
		p["threadId"], p["id"], p["ordinal"],
	)

	return err
}

func projectProviderThreadUpdated(
	ctx context.Context,
	tx *sql.Tx,
	p map[string]any,
	payloadJSON string,
) error {
	_, err := tx.ExecContext(
		ctx,
		"INSERT INTO orchestration_v2_projection_provider_threads ("+
			" provider_thread_id, thread_id, owner_node_id, provider, driver,"+
			" provider_instance_id, provider_session_id, status,"+
			" first_run_ordinal, last_run_ordinal, updated_at, payload_json"+
			") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)"+
			" ON CONFLICT(provider_thread_id) DO UPDATE SET"+
			"  status = excluded.status, updated_at = excluded.updated_at,"+
			"  payload_json = excluded.payload_json",
		p["id"], p["appThreadId"], p["ownerNodeId"], p["providerInstanceId"],
		p["driver"], p["providerInstanceId"], p["providerSessionId"], p["status"],
		p["firstRunOrdinal"], p["lastRunOrdinal"], p["updatedAt"], payloadJSON,
	)

	return err
}

func refreshOptionalCounts(
	ctx context.Context,
	tx *sql.Tx,
	touched map[string]bool,
	tables map[string]bool,
) error {
	if len(touched) == 0 || !tables["orchestration_v2_projection_thread_item_counts"] {
		return nil
	}

	rows, err := tx.QueryContext(
		ctx, "PRAGMA table_info(orchestration_v2_projection_thread_item_counts)",
	)
	if err != nil {
		return nil
	}

	cols := map[string]bool{}

	for rows.Next() {
		var (
			cid         int
			name, ctype string
			notnull, pk int
			dflt        any
		)

		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil {
			cols[name] = true
		}
	}

	_ = rows.Close()

	if !cols["thread_id"] || !cols["item_count"] {
		return nil
	}

	for tid := range touched {
		var count int

		_ = tx.QueryRowContext(
			ctx,
			"SELECT COUNT(*) FROM orchestration_v2_projection_turn_items WHERE thread_id = ?",
			tid,
		).Scan(&count)

		_, err := tx.ExecContext(
			ctx,
			"INSERT INTO orchestration_v2_projection_thread_item_counts (thread_id, item_count)"+
				" VALUES (?, ?) ON CONFLICT(thread_id)"+
				" DO UPDATE SET item_count = excluded.item_count",
			tid, count,
		)
		if err != nil {
			return err
		}
	}

	return nil
}

func updateProjectionCursor(ctx context.Context, tx *sql.Tx, maxSeq int) error {
	_, err := tx.ExecContext(
		ctx,
		"INSERT INTO orchestration_v2_projection_metadata ("+
			" projection_name, schema_version, last_sequence, updated_at"+
			") VALUES ('thread-projections', 2, ?, ?)"+
			" ON CONFLICT(projection_name) DO UPDATE SET"+
			"  schema_version = excluded.schema_version,"+
			"  last_sequence = excluded.last_sequence,"+
			"  updated_at = excluded.updated_at",
		maxSeq, harnesses.UTCISO(time.Now().UTC()),
	)

	return err
}
