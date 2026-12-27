package t3code

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/zirachw/tether/internal/harnesses"
	"github.com/zirachw/tether/internal/paths"
)

type projectRow struct {
	normRoot  string
	projectID string
	rawRoot   string
}

type activeThreadRef struct {
	threadID   string
	projectID  string
	archivedAt string
}

type deletedThreadRef struct {
	threadID  string
	projectID string
}

type threadKey struct {
	driver   string
	nativeID string
}

type msgPair struct {
	role string
	text string
}

type t3Event struct {
	id          string
	eventType   string
	occurredAt  string
	payloadJSON string
}

type rawEventRow struct {
	seq         int
	eventType   string
	payloadJSON string
}

const (
	eventPrefix = "tether-sync:v1"
	seenFile    = "t3-sync.json"
)

func loadProjects(
	ctx context.Context,
	db *sql.DB,
	systemName string,
) ([]projectRow, error) {
	rows, err := db.QueryContext(
		ctx,
		"SELECT project_id, workspace_root FROM projection_projects WHERE deleted_at IS NULL",
	)
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }()

	var projects []projectRow

	for rows.Next() {
		var pid, root string
		if err := rows.Scan(&pid, &root); err == nil && root != "" {
			projects = append(projects, projectRow{
				normRoot:  paths.NormalizeFSPath(root, systemName),
				projectID: pid,
				rawRoot:   root,
			})
		}
	}

	sort.Slice(projects, func(i, j int) bool {
		return len(projects[i].normRoot) > len(projects[j].normRoot)
	})

	return projects, rows.Err()
}

func matchProject(
	cwd string,
	projects []projectRow,
	systemName string,
	matchSubfolders bool,
) (string, string, bool) {
	normCWD := paths.NormalizeFSPath(cwd, systemName)

	sep := "/"
	if systemName == "Windows" {
		sep = `\`
	}

	for _, proj := range projects {
		if normCWD == proj.normRoot {
			return proj.projectID, proj.rawRoot, true
		}

		// Every folder is a subfolder of its drive, so a drive takes only its own chats
		root := strings.TrimRight(proj.normRoot, sep)
		isDrive := root == "" || strings.HasSuffix(root, ":")

		if matchSubfolders && !isDrive && strings.HasPrefix(normCWD, root+sep) {
			return proj.projectID, proj.rawRoot, true
		}
	}

	return "", "", false
}

func loadExistingThreads(
	ctx context.Context,
	db *sql.DB,
) (map[threadKey]activeThreadRef, map[threadKey]deletedThreadRef, error) {
	activeByID, deletedByID, err := loadThreadIndex(ctx, db)
	if err != nil {
		return nil, nil, err
	}

	activeMap := map[threadKey]activeThreadRef{}
	deletedMap := map[threadKey]deletedThreadRef{}

	if err := mapRuntimeThreads(
		ctx, db, activeByID, deletedByID, activeMap, deletedMap,
	); err != nil {
		return nil, nil, err
	}

	if err := mapProviderEvents(
		ctx, db, activeByID, deletedByID, activeMap, deletedMap,
	); err != nil {
		return nil, nil, err
	}

	return activeMap, deletedMap, nil
}

func loadThreadIndex(
	ctx context.Context,
	db *sql.DB,
) (map[string]activeThreadRef, map[string]string, error) {
	activeByID := map[string]activeThreadRef{}
	deletedByID := map[string]string{}

	rows, err := db.QueryContext(
		ctx,
		"SELECT thread_id, project_id, archived_at, deleted_at"+
			" FROM orchestration_v2_projection_threads",
	)
	if err != nil {
		return nil, nil, err
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			tid, pid  string
			arch, del sql.NullString
		)

		if err := rows.Scan(&tid, &pid, &arch, &del); err != nil {
			continue
		}

		if del.Valid {
			deletedByID[tid] = pid
		} else {
			activeByID[tid] = activeThreadRef{
				threadID:   tid,
				projectID:  pid,
				archivedAt: arch.String,
			}
		}
	}

	_ = rows.Close()

	if err := mergeCreatedThreadEvents(ctx, db, activeByID, deletedByID); err != nil {
		return nil, nil, err
	}

	return activeByID, deletedByID, nil
}

func mergeCreatedThreadEvents(
	ctx context.Context,
	db *sql.DB,
	activeByID map[string]activeThreadRef,
	deletedByID map[string]string,
) error {
	rows, err := db.QueryContext(
		ctx,
		"SELECT thread_id, payload_json FROM orchestration_v2_events"+
			" WHERE event_type = 'thread.created'",
	)
	if err != nil {
		return err
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var tid, payloadJSON string
		if err := rows.Scan(&tid, &payloadJSON); err != nil {
			continue
		}

		if _, gone := deletedByID[tid]; gone {
			continue
		}

		var payload struct {
			ProjectID  string  `json:"projectId"`
			ArchivedAt *string `json:"archivedAt"`
			DeletedAt  *string `json:"deletedAt"`
		}

		if err := json.Unmarshal([]byte(payloadJSON), &payload); err != nil {
			continue
		}

		if payload.DeletedAt != nil || payload.ProjectID == "" {
			continue
		}

		if _, exists := activeByID[tid]; !exists {
			arch := ""
			if payload.ArchivedAt != nil {
				arch = *payload.ArchivedAt
			}

			activeByID[tid] = activeThreadRef{
				threadID:   tid,
				projectID:  payload.ProjectID,
				archivedAt: arch,
			}
		}
	}

	return rows.Err()
}

func mapRuntimeThreads(
	ctx context.Context,
	db *sql.DB,
	activeByID map[string]activeThreadRef,
	deletedByID map[string]string,
	activeMap map[threadKey]activeThreadRef,
	deletedMap map[threadKey]deletedThreadRef,
) error {
	rows, err := db.QueryContext(
		ctx,
		"SELECT thread_id, provider_name, resume_cursor_json FROM provider_session_runtime"+
			" WHERE resume_cursor_json IS NOT NULL",
	)
	if err != nil {
		return err
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var tid, driver, resumeJSON string
		if err := rows.Scan(&tid, &driver, &resumeJSON); err != nil {
			continue
		}

		var cursor map[string]any
		if err := json.Unmarshal([]byte(resumeJSON), &cursor); err != nil {
			continue
		}

		nativeID := firstString(cursor, "resume", "sessionId", "threadId")
		if nativeID == "" {
			continue
		}

		key := threadKey{driver: driver, nativeID: nativeID}
		if pid, del := deletedByID[tid]; del {
			deletedMap[key] = deletedThreadRef{threadID: tid, projectID: pid}
		} else if ref, ok := activeByID[tid]; ok {
			activeMap[key] = ref
		}
	}

	return rows.Err()
}

func mapProviderEvents(
	ctx context.Context,
	db *sql.DB,
	activeByID map[string]activeThreadRef,
	deletedByID map[string]string,
	activeMap map[threadKey]activeThreadRef,
	deletedMap map[threadKey]deletedThreadRef,
) error {
	rows, err := db.QueryContext(
		ctx,
		"SELECT thread_id, payload_json FROM orchestration_v2_events"+
			" WHERE event_type = 'provider-thread.updated'",
	)
	if err != nil {
		return err
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var tid, payloadJSON string
		if err := rows.Scan(&tid, &payloadJSON); err != nil {
			continue
		}

		var payload struct {
			NativeThreadRef struct {
				Driver   string `json:"driver"`
				NativeID string `json:"nativeId"`
			} `json:"nativeThreadRef"`
		}

		if err := json.Unmarshal([]byte(payloadJSON), &payload); err != nil {
			continue
		}

		driver := payload.NativeThreadRef.Driver
		nativeID := payload.NativeThreadRef.NativeID

		if driver == "" || nativeID == "" {
			continue
		}

		key := threadKey{driver: driver, nativeID: nativeID}
		if pid, del := deletedByID[tid]; del {
			if _, ok := deletedMap[key]; !ok {
				deletedMap[key] = deletedThreadRef{threadID: tid, projectID: pid}
			}
		} else if ref, ok := activeByID[tid]; ok {
			if _, exists := activeMap[key]; !exists {
				activeMap[key] = ref
			}
		}
	}

	return rows.Err()
}

func loadThreadMessagesAndOrdinal(
	ctx context.Context,
	db *sql.DB,
	threadID string,
) ([]msgPair, int, error) {
	byID := map[string]msgPair{}

	rows, err := db.QueryContext(
		ctx,
		"SELECT message_id, role, payload_json FROM orchestration_v2_projection_messages"+
			" WHERE thread_id = ?",
		threadID,
	)
	if err != nil {
		return nil, 0, err
	}

	for rows.Next() {
		var mid, role, payloadJSON string
		if err := rows.Scan(&mid, &role, &payloadJSON); err != nil {
			continue
		}

		var p struct {
			Text string `json:"text"`
		}

		_ = json.Unmarshal([]byte(payloadJSON), &p)
		byID[mid] = msgPair{role: role, text: strings.TrimSpace(p.Text)}
	}

	_ = rows.Close()

	if err := mergeMessageEvents(ctx, db, threadID, byID); err != nil {
		return nil, 0, err
	}

	maxOrd, err := loadMaxOrdinal(ctx, db, threadID)
	if err != nil {
		return nil, 0, err
	}

	out := make([]msgPair, 0, len(byID))
	for _, pair := range byID {
		out = append(out, pair)
	}

	return out, maxOrd, nil
}

func mergeMessageEvents(
	ctx context.Context,
	db *sql.DB,
	threadID string,
	byID map[string]msgPair,
) error {
	rows, err := db.QueryContext(
		ctx,
		"SELECT payload_json FROM orchestration_v2_events"+
			" WHERE thread_id = ? AND event_type = 'message.updated'",
		threadID,
	)
	if err != nil {
		return err
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var payloadJSON string
		if err := rows.Scan(&payloadJSON); err != nil {
			continue
		}

		var p struct {
			ID   string `json:"id"`
			Role string `json:"role"`
			Text string `json:"text"`
		}

		if err := json.Unmarshal([]byte(payloadJSON), &p); err == nil &&
			p.ID != "" && p.Role != "" {
			byID[p.ID] = msgPair{role: p.Role, text: strings.TrimSpace(p.Text)}
		}
	}

	return rows.Err()
}

func loadMaxOrdinal(ctx context.Context, db *sql.DB, threadID string) (int, error) {
	var maxOrd int

	row := db.QueryRowContext(
		ctx,
		"SELECT COALESCE(MAX(ordinal), 0) FROM orchestration_v2_projection_turn_items"+
			" WHERE thread_id = ?",
		threadID,
	)
	_ = row.Scan(&maxOrd)

	rows, err := db.QueryContext(
		ctx,
		"SELECT payload_json FROM orchestration_v2_events"+
			" WHERE thread_id = ? AND event_type = 'turn-item.updated'",
		threadID,
	)
	if err != nil {
		return maxOrd, err
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var payloadJSON string
		if err := rows.Scan(&payloadJSON); err != nil {
			continue
		}

		var p struct {
			Ordinal int `json:"ordinal"`
		}

		if err := json.Unmarshal([]byte(payloadJSON), &p); err == nil && p.Ordinal > maxOrd {
			maxOrd = p.Ordinal
		}
	}

	return maxOrd, rows.Err()
}

func findMissingMessages(
	existing []msgPair,
	transcript []harnesses.TranscriptMessage,
) []harnesses.TranscriptMessage {
	counts := map[msgPair]int{}
	for _, pair := range existing {
		counts[msgPair{role: pair.role, text: strings.TrimSpace(pair.text)}]++
	}

	var missing []harnesses.TranscriptMessage

	for _, msg := range transcript {
		key := msgPair{role: msg.Role, text: strings.TrimSpace(msg.Text)}
		if counts[key] > 0 {
			counts[key]--
		} else {
			missing = append(missing, msg)
		}
	}

	return missing
}

func makeMessageEvents(
	threadID string,
	ordinal int,
	msg harnesses.TranscriptMessage,
	keySuffix string,
) []t3Event {
	msgID := fmt.Sprintf("%s:sync:%s", threadID, keySuffix)
	itemID := fmt.Sprintf("%s:turn-item:%s:%s", eventPrefix, threadID, keySuffix)
	msgBytes, _ := json.Marshal(buildMessagePayload(threadID, msgID, msg))
	itemBytes, _ := json.Marshal(buildTurnItemPayload(threadID, msgID, itemID, ordinal, msg))

	return []t3Event{
		{
			id:          fmt.Sprintf("%s:message:%s:%s", eventPrefix, threadID, keySuffix),
			eventType:   "message.updated",
			occurredAt:  msg.CreatedAt,
			payloadJSON: string(msgBytes),
		},
		{
			id:          itemID,
			eventType:   "turn-item.updated",
			occurredAt:  msg.CreatedAt,
			payloadJSON: string(itemBytes),
		},
	}
}

func buildMessagePayload(
	threadID string,
	msgID string,
	msg harnesses.TranscriptMessage,
) map[string]any {
	createdBy := "agent"
	if msg.Role == "user" {
		createdBy = "user"
	}

	return map[string]any{
		"createdBy":      createdBy,
		"creationSource": "server",
		"id":             msgID,
		"threadId":       threadID,
		"runId":          nil,
		"nodeId":         nil,
		"role":           msg.Role,
		"text":           msg.Text,
		"attachments":    []any{},
		"streaming":      false,
		"createdAt":      msg.CreatedAt,
		"updatedAt":      msg.CreatedAt,
	}
}

func buildTurnItemPayload(
	threadID string,
	msgID string,
	itemID string,
	ordinal int,
	msg harnesses.TranscriptMessage,
) map[string]any {
	item := map[string]any{
		"id":               itemID,
		"threadId":         threadID,
		"runId":            nil,
		"nodeId":           nil,
		"providerThreadId": nil,
		"providerTurnId":   nil,
		"nativeItemRef":    nil,
		"parentItemId":     nil,
		"ordinal":          ordinal,
		"status":           "completed",
		"title":            nil,
		"startedAt":        msg.CreatedAt,
		"completedAt":      msg.CreatedAt,
		"updatedAt":        msg.CreatedAt,
		"messageId":        msgID,
		"text":             msg.Text,
	}

	if msg.Role == "user" {
		item["createdBy"] = "user"
		item["creationSource"] = "server"
		item["type"] = "user_message"
		item["inputIntent"] = "turn_start"
		item["attachments"] = []any{}
	} else {
		item["type"] = "assistant_message"
		item["streaming"] = false
	}

	return item
}

func makeResumeCursor(driver string, threadID string, nativeID string) map[string]string {
	if driver == "claudeAgent" {
		return map[string]string{"threadId": threadID, "resume": nativeID}
	}

	if driver == "codex" {
		return map[string]string{"threadId": nativeID}
	}

	return map[string]string{"sessionId": nativeID}
}

func insertV2Event(
	ctx context.Context,
	tx *sql.Tx,
	ev t3Event,
	threadID string,
	driver any,
	providerInstanceID any,
) error {
	_, err := tx.ExecContext(
		ctx,
		"INSERT OR IGNORE INTO orchestration_v2_events ("+
			" event_id, command_id, thread_id, run_id, node_id, provider,"+
			" raw_event_id, event_type, occurred_at, payload_json, driver, provider_instance_id"+
			") VALUES (?, NULL, ?, NULL, NULL, NULL, NULL, ?, ?, ?, ?, ?)",
		ev.id, threadID, ev.eventType, ev.occurredAt, ev.payloadJSON, driver, providerInstanceID,
	)

	return err
}

func appendMissingTurns(
	ctx context.Context,
	db *sql.DB,
	session harnesses.NormalizedSession,
	threadID string,
	missing []harnesses.TranscriptMessage,
	maxOrdinal int,
) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	defer func() { _ = tx.Rollback() }()

	ordinal := maxOrdinal
	for idx, msg := range missing {
		ordinal++
		raw := fmt.Sprintf("%s:%d:%s:%s", session.NativeID, ordinal, msg.Role, msg.Text)
		sum := sha256.Sum256([]byte(raw))
		keySuffix := fmt.Sprintf("%06d-%03d-%s", ordinal, idx, hex.EncodeToString(sum[:6]))

		for _, ev := range makeMessageEvents(threadID, ordinal, msg, keySuffix) {
			if err := insertV2Event(ctx, tx, ev, threadID, nil, nil); err != nil {
				return err
			}
		}
	}

	cursorBytes, _ := json.Marshal(makeResumeCursor(session.Driver, threadID, session.NativeID))

	_, err = tx.ExecContext(
		ctx,
		"UPDATE provider_session_runtime SET last_seen_at = ?, resume_cursor_json = ?"+
			" WHERE thread_id = ? AND provider_name = ?",
		session.UpdatedAt, string(cursorBytes), threadID, session.Driver,
	)
	if err != nil {
		return err
	}

	if err := updateThreadMetadata(
		ctx, tx, threadID, session.UpdatedAt, session.Title,
	); err != nil {
		return err
	}

	return tx.Commit()
}

func updateThreadMetadata(
	ctx context.Context,
	tx *sql.Tx,
	threadID string,
	updatedAt string,
	title string,
) error {
	var (
		currentUpdated sql.NullString
		payloadJSON    string
	)

	err := tx.QueryRowContext(
		ctx,
		"SELECT updated_at, payload_json FROM orchestration_v2_projection_threads"+
			" WHERE thread_id = ?",
		threadID,
	).Scan(&currentUpdated, &payloadJSON)
	if err != nil {
		return nil
	}

	bestUpdated := updatedAt
	if currentUpdated.String > bestUpdated {
		bestUpdated = currentUpdated.String
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(payloadJSON), &payload); err != nil {
		return err
	}

	payload["updatedAt"] = bestUpdated
	if title != "" && title != "Untitled thread" {
		payload["title"] = title
	}

	encoded, _ := json.Marshal(payload)
	_, err = tx.ExecContext(
		ctx,
		"UPDATE orchestration_v2_projection_threads"+
			" SET title = ?, updated_at = ?, payload_json = ?"+
			" WHERE thread_id = ?",
		payload["title"], bestUpdated, string(encoded), threadID,
	)

	return err
}

func createImportedThread(
	ctx context.Context,
	db *sql.DB,
	session harnesses.NormalizedSession,
	threadID string,
	projectID string,
	workspaceRoot string,
	parentThreadID string,
) error {
	provThreadID := fmt.Sprintf(
		"provider-thread:provider:%s:provider-instance:%s:native-thread:%s",
		session.Driver, session.ProviderInstanceID, session.NativeID,
	)
	threadBytes, _ := json.Marshal(
		buildThreadPayload(session, threadID, projectID, provThreadID, parentThreadID),
	)
	provBytes, _ := json.Marshal(buildProviderThreadPayload(session, threadID, provThreadID))

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	defer func() { _ = tx.Rollback() }()

	createdEv := t3Event{
		id:          fmt.Sprintf("%s:thread:%s:created", eventPrefix, threadID),
		eventType:   "thread.created",
		occurredAt:  session.CreatedAt,
		payloadJSON: string(threadBytes),
	}
	if err := insertV2Event(
		ctx, tx, createdEv, threadID, nil, session.ProviderInstanceID,
	); err != nil {
		return err
	}

	for idx, msg := range session.Messages {
		keySuffix := fmt.Sprintf("%06d", idx)
		for _, ev := range makeMessageEvents(threadID, idx+1, msg, keySuffix) {
			if err := insertV2Event(ctx, tx, ev, threadID, nil, nil); err != nil {
				return err
			}
		}
	}

	provEv := t3Event{
		id:          fmt.Sprintf("%s:provider-thread:%s", eventPrefix, provThreadID),
		eventType:   "provider-thread.updated",
		occurredAt:  session.UpdatedAt,
		payloadJSON: string(provBytes),
	}
	if err := insertV2Event(
		ctx, tx, provEv, threadID, session.Driver, session.ProviderInstanceID,
	); err != nil {
		return err
	}

	if err := upsertProviderRuntime(ctx, tx, session, threadID, workspaceRoot); err != nil {
		return err
	}

	return tx.Commit()
}

func buildThreadPayload(
	session harnesses.NormalizedSession,
	threadID string,
	projectID string,
	provThreadID string,
	parentThreadID string,
) map[string]any {
	var parentVal, relVal, forkedFrom any

	rootThreadID := threadID

	if parentThreadID != "" {
		parentVal = parentThreadID
		relVal = "fork"
		rootThreadID = parentThreadID
		forkedFrom = map[string]string{"threadId": parentThreadID}
	}

	var archivedAt any
	if session.Archived {
		archivedAt = session.UpdatedAt
	}

	return map[string]any{
		"createdBy":          "system",
		"creationSource":     "server",
		"id":                 threadID,
		"projectId":          projectID,
		"title":              session.Title,
		"providerInstanceId": session.ProviderInstanceID,
		"modelSelection": map[string]string{
			"instanceId": session.ProviderInstanceID,
			"model":      session.Model,
		},
		"runtimeMode":            "full-access",
		"interactionMode":        "default",
		"branch":                 nil,
		"worktreePath":           nil,
		"linkedPullRequest":      nil,
		"branchPullRequest":      nil,
		"activeProviderThreadId": provThreadID,
		"historyOrigin":          "v1_import",
		"lineage": map[string]any{
			"parentThreadId":       parentVal,
			"relationshipToParent": relVal,
			"rootThreadId":         rootThreadID,
		},
		"forkedFrom":      forkedFrom,
		"createdAt":       session.CreatedAt,
		"updatedAt":       session.UpdatedAt,
		"archivedAt":      archivedAt,
		"settledOverride": "settled",
		"settledAt":       session.UpdatedAt,
		"unsettledAt":     nil,
		"snoozedUntil":    nil,
		"snoozedAt":       nil,
		"pinnedAt":        nil,
		"pinOrderKey":     nil,
		"activeOrderKey":  nil,
		"lastVisitedAt":   nil,
		"deletedAt":       nil,
	}
}

func buildProviderThreadPayload(
	session harnesses.NormalizedSession,
	threadID string,
	provThreadID string,
) map[string]any {
	return map[string]any{
		"id":                 provThreadID,
		"driver":             session.Driver,
		"providerInstanceId": session.ProviderInstanceID,
		"providerSessionId":  nil,
		"appThreadId":        threadID,
		"ownerNodeId":        nil,
		"nativeThreadRef": map[string]string{
			"driver":   session.Driver,
			"nativeId": session.NativeID,
			"strength": "strong",
		},
		"nativeConversationHeadRef": nil,
		"status":                    "idle",
		"firstRunOrdinal":           nil,
		"lastRunOrdinal":            nil,
		"handoffIds":                []any{},
		"forkedFrom":                nil,
		"pendingBackgroundTasks":    []any{},
		"createdAt":                 session.CreatedAt,
		"updatedAt":                 session.UpdatedAt,
	}
}

func upsertProviderRuntime(
	ctx context.Context,
	tx *sql.Tx,
	session harnesses.NormalizedSession,
	threadID string,
	workspaceRoot string,
) error {
	cursorBytes, _ := json.Marshal(makeResumeCursor(session.Driver, threadID, session.NativeID))
	runtimeBytes, _ := json.Marshal(map[string]string{"cwd": workspaceRoot})

	_, err := tx.ExecContext(
		ctx,
		"INSERT INTO provider_session_runtime ("+
			" thread_id, provider_name, adapter_key, runtime_mode, status,"+
			" last_seen_at, resume_cursor_json, runtime_payload_json, provider_instance_id"+
			") VALUES (?, ?, ?, 'full-access', 'stopped', ?, ?, ?, ?)"+
			" ON CONFLICT(thread_id) DO UPDATE SET"+
			"  last_seen_at = excluded.last_seen_at,"+
			"  resume_cursor_json = excluded.resume_cursor_json",
		threadID, session.Driver, session.Driver, session.UpdatedAt,
		string(cursorBytes), string(runtimeBytes), session.ProviderInstanceID,
	)

	return err
}

func setThreadLifecycle(
	ctx context.Context,
	db *sql.DB,
	threadID string,
	archivedAt any,
	clearDeleted bool,
) error {
	if clearDeleted {
		_, err := db.ExecContext(
			ctx,
			"UPDATE orchestration_v2_projection_threads"+
				" SET archived_at = ?, deleted_at = NULL WHERE thread_id = ?",
			archivedAt, threadID,
		)

		return err
	}

	_, err := db.ExecContext(
		ctx,
		"UPDATE orchestration_v2_projection_threads SET archived_at = ? WHERE thread_id = ?",
		archivedAt, threadID,
	)

	return err
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}

	return ""
}
