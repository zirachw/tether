package harnesses

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/zirachw/tether/internal/sqlite"
	"github.com/zirachw/tether/internal/system"
)

type openCodeSessionRow struct {
	sid        string
	parentID   string
	forkID     string
	directory  string
	title      string
	model      string
	createdMS  int64
	updatedMS  int64
	archivedMS int64
	isArchived bool
}

const opencodeTimeout = 120 * time.Second

func parseJSONObject(raw string) map[string]any {
	if strings.TrimSpace(raw) == "" {
		return map[string]any{}
	}

	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return map[string]any{}
	}

	return out
}

func readOpenCodeParts(parts []map[string]any) (string, []string) {
	var (
		texts []string
		tools []string
	)

	for _, part := range parts {
		switch asStr(part["type"]) {
		case "text":
			if t := strings.TrimSpace(asStr(part["text"])); t != "" {
				texts = append(texts, t)
			}
		case "tool":
			name := firstNonEmpty(asStr(part["name"]), asStr(part["tool"]))
			detail := ""

			if st, ok := part["state"].(map[string]any); ok && st["input"] != nil {
				detail = fmt.Sprint(st["input"])
			}

			tools = append(tools, ToolNote(name, detail))
		}
	}

	return strings.Join(texts, "\n\n"), tools
}

func readOpenCodeMessage(raw string, stored []map[string]any) (string, []string) {
	parts := stored
	if len(parts) == 0 {
		obj := parseJSONObject(raw)
		if inline, ok := obj["content"].([]any); ok {
			for _, item := range inline {
				if m, ok := item.(map[string]any); ok {
					parts = append(parts, m)
				}
			}
		}
	}

	text, tools := readOpenCodeParts(parts)
	if text == "" {
		obj := parseJSONObject(raw)
		for _, key := range []string{"text", "content"} {
			if s, ok := obj[key].(string); ok && strings.TrimSpace(s) != "" {
				text = strings.TrimSpace(s)

				break
			}
		}
	}

	return text, tools
}

func readOpenCodeModel(raw string) string {
	obj := parseJSONObject(raw)
	if id, pid := asStr(obj["id"]), asStr(obj["providerID"]); id != "" && pid != "" {
		return pid + "/" + id
	}

	return firstNonEmpty(raw, "opencode")
}

func LoadOpenCodeSessions(
	ctx context.Context,
	dbPath string,
	includeArchived bool,
) []NormalizedSession {
	if info, err := os.Stat(dbPath); err != nil || info.IsDir() {
		return nil
	}

	db, err := sqlite.OpenRO(dbPath)
	if err != nil {
		return nil
	}

	defer func() { _ = db.Close() }()

	tables, err := sqlite.TableNames(ctx, db)
	if err != nil || !tables["session_v2"] || !tables["session_message"] {
		return nil
	}

	partsByMsg := map[string][]map[string]any{}
	if tables["session_part"] {
		partsByMsg = loadOpenCodeParts(ctx, db)
	}

	return queryOpenCodeSessions(ctx, db, partsByMsg, includeArchived)
}

func loadOpenCodeParts(ctx context.Context, db *sql.DB) map[string][]map[string]any {
	partsByMsg := map[string][]map[string]any{}

	rows, err := db.QueryContext(
		ctx,
		"SELECT message_id, type, data FROM session_part"+
			" WHERE type IN ('text', 'tool') ORDER BY message_id, ordinal",
	)
	if err != nil {
		return partsByMsg
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			msgID, kind string
			data        sql.NullString
		)

		if rows.Scan(&msgID, &kind, &data) == nil {
			obj := parseJSONObject(data.String)
			obj["type"] = kind
			partsByMsg[msgID] = append(partsByMsg[msgID], obj)
		}
	}

	return partsByMsg
}

func queryOpenCodeSessions(
	ctx context.Context,
	db *sql.DB,
	partsByMsg map[string][]map[string]any,
	includeArchived bool,
) []NormalizedSession {
	rawRows := loadOpenCodeSessionRows(ctx, db, includeArchived)

	var sessions []NormalizedSession

	for _, row := range rawRows {
		messages := loadOpenCodeMessages(ctx, db, row.sid, partsByMsg)
		if len(messages) == 0 {
			continue
		}

		cleanTitle := strings.TrimSpace(row.title)
		if cleanTitle == "" {
			cleanTitle = firstUserMessageText(messages)
		}

		sessions = append(sessions, NormalizedSession{
			Driver:             "opencode",
			ProviderInstanceID: "opencode",
			NativeID:           row.sid,
			CWD:                row.directory,
			Title:              firstTitleLine(cleanTitle),
			Model:              readOpenCodeModel(row.model),
			CreatedAt:          isoFromEpoch(row.createdMS, messages[0].CreatedAt),
			UpdatedAt:          isoFromEpoch(row.updatedMS, messages[len(messages)-1].CreatedAt),
			Messages:           messages,
			ForkedFromNativeID: row.forkID,
			Archived:           row.isArchived,
		})
	}

	return sessions
}

func loadOpenCodeSessionRows(
	ctx context.Context,
	db *sql.DB,
	includeArchived bool,
) []openCodeSessionRow {
	query := "SELECT id, parent_id, fork_session_id, directory, title, model," +
		" time_created, time_updated, time_archived FROM session_v2"
	if !includeArchived {
		query += " WHERE time_archived IS NULL"
	}

	query += " ORDER BY time_updated DESC"

	sRows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil
	}

	defer func() { _ = sRows.Close() }()

	var out []openCodeSessionRow

	for sRows.Next() {
		var (
			sid        string
			parentID   sql.NullString
			forkID     sql.NullString
			directory  sql.NullString
			title      sql.NullString
			model      sql.NullString
			createdMS  sql.NullInt64
			updatedMS  sql.NullInt64
			archivedMS sql.NullInt64
		)

		err := sRows.Scan(
			&sid, &parentID, &forkID, &directory, &title, &model,
			&createdMS, &updatedMS, &archivedMS,
		)
		if err != nil || directory.String == "" || (parentID.String != "" && forkID.String == "") {
			continue
		}

		out = append(out, openCodeSessionRow{
			sid:        sid,
			parentID:   parentID.String,
			forkID:     forkID.String,
			directory:  directory.String,
			title:      title.String,
			model:      model.String,
			createdMS:  createdMS.Int64,
			updatedMS:  updatedMS.Int64,
			archivedMS: archivedMS.Int64,
			isArchived: archivedMS.Valid && archivedMS.Int64 > 0,
		})
	}

	return out
}

func loadOpenCodeMessages(
	ctx context.Context,
	db *sql.DB,
	sid string,
	partsByMsg map[string][]map[string]any,
) []TranscriptMessage {
	mRows, err := db.QueryContext(
		ctx,
		"SELECT id, type, time_created, data FROM session_message"+
			" WHERE session_id = ? AND type IN ('user', 'assistant') ORDER BY seq, time_created",
		sid,
	)
	if err != nil {
		return nil
	}

	defer func() { _ = mRows.Close() }()

	var (
		messages []TranscriptMessage
		tools    []string
	)

	for mRows.Next() {
		var (
			msgID, role string
			msgTS       sql.NullInt64
			msgData     sql.NullString
		)

		if mRows.Scan(&msgID, &role, &msgTS, &msgData) != nil {
			continue
		}

		text, used := readOpenCodeMessage(msgData.String, partsByMsg[msgID])
		tools = append(tools, used...)

		if text == "" {
			continue
		}

		messages = append(messages, TranscriptMessage{
			Role:      role,
			Text:      text,
			CreatedAt: isoFromEpoch(msgTS.Int64, UTCISO(time.Now())),
			UUID:      msgID,
			Tools:     tools,
		})
		tools = nil
	}

	return messages
}

func OpenCodeDocument(job ShareJob, copyID string) map[string]any {
	zero := map[string]any{
		"input":     0,
		"output":    0,
		"reasoning": 0,
		"cache":     map[string]int{"read": 0, "write": 0},
	}
	model := map[string]any{
		"id":         job.Session.Model,
		"providerID": job.Session.Driver,
		"variant":    "default",
	}

	messages := make([]map[string]any, 0, len(job.Texts))

	for idx, item := range job.Texts {
		moment := ISOToMS(item.CreatedAt)
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", copyID, idx)))
		digest := hex.EncodeToString(sum[:])

		msg := map[string]any{
			"id":   fmt.Sprintf("msg_%08d%s", idx, digest[:18]),
			"time": map[string]int64{"created": moment},
			"type": item.Role,
		}

		if item.Role == "user" {
			msg["text"] = item.Text
			msg["files"] = []any{}
		} else {
			msg["time"] = map[string]int64{"created": moment, "completed": moment}
			msg["agent"] = "build"
			msg["model"] = model
			msg["content"] = []map[string]any{{"type": "text", "text": item.Text}}
			msg["finish"] = "stop"
			msg["cost"] = 0
			msg["tokens"] = zero
		}

		messages = append(messages, msg)
	}

	last := ISOToMS(job.Texts[len(job.Texts)-1].CreatedAt)
	times := map[string]int64{"created": ISOToMS(job.Texts[0].CreatedAt), "updated": last}

	if job.Session.Archived {
		times["archived"] = last
	}

	return map[string]any{
		"info": map[string]any{
			"id":        copyID,
			"projectID": "global",
			"title":     job.Session.Title,
			"time":      times,
			"cost":      0,
			"tokens":    zero,
			"location":  map[string]string{"directory": job.Session.CWD},
		},
		"messages": messages,
	}
}

func WriteOpenCode(ctx context.Context, jobs []ShareJob, command []string) []WriteResult {
	tmpDir, err := os.MkdirTemp("", "tether-opencode-*")
	if err != nil {
		results := make([]WriteResult, len(jobs))
		for i := range results {
			results[i] = WriteResult{Error: err.Error()}
		}

		return results
	}

	defer func() { _ = os.RemoveAll(tmpDir) }()

	results := make([]WriteResult, 0, len(jobs))
	for i, job := range jobs {
		system.Progress(ctx, "OpenCode: %d of %d, %s", i+1, len(jobs), job.Session.Title)

		results = append(results, writeOneOpenCodeJob(ctx, tmpDir, job, command))
	}

	return results
}

func writeOneOpenCodeJob(
	ctx context.Context,
	tmpDir string,
	job ShareJob,
	command []string,
) WriteResult {
	copyID := job.CopyID
	if copyID == "" {
		copyID = "ses_" + strings.ReplaceAll(RandomUUID(), "-", "")[:26]
	}

	docBytes, err := json.Marshal(OpenCodeDocument(job, copyID))
	if err != nil {
		return WriteResult{Error: err.Error()}
	}

	filePath := filepath.Join(tmpDir, copyID+".json")
	if err := os.WriteFile(filePath, docBytes, 0o600); err != nil {
		return WriteResult{Error: err.Error()}
	}

	if job.CopyID != "" {
		if err := runOpenCodeSessionCmd(ctx, command, "delete", job.CopyID); err != nil {
			return WriteResult{Error: err.Error()}
		}
	}

	if err := runOpenCodeSessionCmd(
		ctx, command, "import", "--directory", job.Session.CWD, filePath,
	); err != nil {
		return WriteResult{Error: err.Error()}
	}

	return WriteResult{CopyID: copyID}
}

func runOpenCodeSessionCmd(ctx context.Context, command []string, args ...string) error {
	callCtx, cancel := context.WithTimeout(ctx, opencodeTimeout)
	defer cancel()

	fullArgs := append(append([]string{}, command[1:]...), "--standalone", "session")
	fullArgs = append(fullArgs, args...)

	out, runErr := exec.CommandContext(callCtx, command[0], fullArgs...).CombinedOutput()
	if runErr != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = runErr.Error()
		}

		return fmt.Errorf("OpenCode refused a chat: %s", msg)
	}

	return nil
}
