package harnesses

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/sqlite"
	"github.com/zirachw/tether/internal/state"
	"github.com/zirachw/tether/internal/system"
)

type wireField struct {
	num  uint64
	size uint64
	data []byte
}

const (
	agyUserStep      = 14
	agyReplyStep     = 15
	agyStepDone      = 3
	agyUserField     = 19
	agyReplyField    = 20
	agyStepMetaField = 5
	agyZeroTime      = "0001-01-01 00:00:00+00:00"
	agyTimeLayout    = "2006-01-02 15:04:05+00:00"
)

var agySchema = []string{
	"PRAGMA page_size = 32768",
	"PRAGMA auto_vacuum = 2",
	"PRAGMA journal_mode = WAL",
	"PRAGMA user_version = 1",
	"CREATE TABLE `trajectory_meta` (`trajectory_id` text,`cascade_id` text," +
		"`trajectory_type` integer,`source` integer,PRIMARY KEY (`trajectory_id`))",
	"CREATE TABLE `steps` (`idx` integer,`step_type` integer NOT NULL DEFAULT 0," +
		"`status` integer NOT NULL DEFAULT 0," +
		"`has_subtrajectory` numeric NOT NULL DEFAULT false,`metadata` blob," +
		"`error_details` blob,`permissions` blob,`task_details` blob,`render_info` blob," +
		"`step_payload` blob,`step_format` integer NOT NULL DEFAULT 0,PRIMARY KEY (`idx`))",
	"CREATE INDEX `idx_steps_status` ON `steps`(`status`)",
	"CREATE INDEX `idx_steps_step_type` ON `steps`(`step_type`)",
	"CREATE TABLE `gen_metadata` (`idx` integer,`data` blob," +
		"`size` integer NOT NULL DEFAULT 0,PRIMARY KEY (`idx`))",
	"CREATE TABLE `executor_metadata` (`idx` integer,`data` blob,PRIMARY KEY (`idx`))",
	"CREATE TABLE `parent_references` (`idx` integer,`data` blob,PRIMARY KEY (`idx`))",
	"CREATE TABLE `trajectory_metadata_blob` (`id` text DEFAULT \"main\",`data` blob," +
		"PRIMARY KEY (`id`))",
	"CREATE TABLE `battle_mode_infos` (`idx` integer,`data` blob,PRIMARY KEY (`idx`))",
}

func wireNumber(num uint64, value uint64) []byte {
	out := binary.AppendUvarint(nil, num<<3)

	return binary.AppendUvarint(out, value)
}

func wireBytes(num uint64, parts ...[]byte) []byte {
	var body []byte
	for _, part := range parts {
		body = append(body, part...)
	}

	out := binary.AppendUvarint(nil, num<<3|2)
	out = binary.AppendUvarint(out, uint64(len(body)))

	return append(out, body...)
}

func wireText(num uint64, text string) []byte {
	return wireBytes(num, []byte(text))
}

func wireTime(num uint64, moment time.Time) []byte {
	return wireBytes(num, wireNumber(1, uint64(max(moment.Unix(), 0))))
}

func readWire(raw []byte) []wireField {
	var fields []wireField

	for len(raw) > 0 {
		key, used := binary.Uvarint(raw)
		if used <= 0 {
			return nil
		}

		raw = raw[used:]
		field := wireField{num: key >> 3}

		switch key & 7 {
		case 0:
			field.size, used = binary.Uvarint(raw)
		case 1:
			used = 8
		case 2:
			length, head := binary.Uvarint(raw)
			if head <= 0 || length > math.MaxInt32 || int(length) > len(raw)-head {
				return nil
			}

			used = head + int(length)
			field.data = raw[head:used]
		case 5:
			used = 4
		default:
			return nil
		}

		if used <= 0 || used > len(raw) {
			return nil
		}

		raw = raw[used:]

		fields = append(fields, field)
	}

	return fields
}

func wireAt(raw []byte, path ...uint64) wireField {
	var found wireField

	for _, num := range path {
		found = wireField{}

		for _, field := range readWire(raw) {
			if field.num == num {
				found = field

				break
			}
		}

		raw = found.data
	}

	return found
}

func agyStepPayload(msg RenderedMessage) (uint64, []byte, []byte) {
	moment := ParseISO(msg.CreatedAt, EpochTime)
	kind, origin := uint64(agyReplyStep), uint64(2)
	body := wireBytes(agyReplyField, wireText(1, msg.Text))

	if msg.Role == "user" {
		kind, origin = agyUserStep, 4
		body = wireBytes(
			agyUserField, wireText(2, msg.Text), wireBytes(3, wireText(1, msg.Text)),
		)
	}

	meta := append(wireTime(1, moment), wireNumber(3, origin)...)
	meta = append(meta, wireText(12, RandomUUID())...)

	payload := append(wireNumber(1, kind), wireNumber(4, agyStepDone)...)
	payload = append(payload, wireBytes(agyStepMetaField, meta)...)

	return kind, meta, append(payload, body...)
}

// A continued copy has a transcript that starts after the copied messages
func readAgySteps(ctx context.Context, dbPath string, before int) []TranscriptMessage {
	if info, err := os.Stat(dbPath); err != nil || info.IsDir() {
		return nil
	}

	db, err := sqlite.OpenRO(dbPath)
	if err != nil {
		return nil
	}

	defer func() { _ = db.Close() }()

	rows, err := db.QueryContext(
		ctx,
		"SELECT idx, step_type, step_payload FROM steps"+
			" WHERE step_type IN (?, ?) AND (? < 0 OR idx < ?) ORDER BY idx",
		agyUserStep, agyReplyStep, before, before,
	)
	if err != nil {
		return nil
	}

	defer func() { _ = rows.Close() }()

	var messages []TranscriptMessage

	for rows.Next() {
		var (
			idx, kind int
			payload   []byte
		)

		if rows.Scan(&idx, &kind, &payload) != nil {
			return nil
		}

		role, text := "assistant", string(wireAt(payload, agyReplyField, 1).data)
		if kind == agyUserStep {
			role, text = "user", string(wireAt(payload, agyUserField, 2).data)
		}

		if text = strings.TrimSpace(text); text == "" {
			continue
		}

		seconds := min(wireAt(payload, agyStepMetaField, 1, 1).size, math.MaxInt32)
		messages = append(messages, TranscriptMessage{
			Role: role, Text: text, UUID: fmt.Sprintf("step:%d", idx),
			CreatedAt: UTCISO(time.Unix(int64(seconds), 0)),
		})
	}

	return messages
}

func withCopiedAgySteps(
	ctx context.Context,
	summary AntigravitySummary,
	messages []TranscriptMessage,
) []TranscriptMessage {
	before := -1

	if len(messages) > 0 {
		if _, err := fmt.Sscanf(messages[0].UUID, "step:%d", &before); err != nil || before == 0 {
			return messages
		}
	}

	dbPath := filepath.Join(summary.RootDir, "conversations", summary.ConversationID+".db")

	return append(readAgySteps(ctx, dbPath, before), messages...)
}

func folderURI(folder string) string {
	slash := filepath.ToSlash(strings.ReplaceAll(folder, `\`, "/"))
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}

	return (&url.URL{Scheme: "file", Path: slash}).String()
}

func AntigravityShareRoot(p paths.Paths) string {
	for _, root := range append([]string{p.AntigravityData()}, p.AntigravityExtraRoots...) {
		if _, err := os.Stat(filepath.Join(root, "conversation_summaries.db")); err == nil {
			return root
		}
	}

	return ""
}

func WriteAntigravity(
	ctx context.Context,
	p paths.Paths,
	jobs []ShareJob,
	backup *state.RunBackup,
) ([]WriteResult, error) {
	root := AntigravityShareRoot(p)
	if root == "" {
		return nil, errors.New("no Antigravity chat list yet, so open Antigravity once first")
	}

	if backup != nil {
		if err := backup.Save(filepath.Join(root, "conversation_summaries.db")); err != nil {
			return nil, err
		}
	}

	results := make([]WriteResult, 0, len(jobs))

	for i, job := range jobs {
		system.Progress(ctx, "Antigravity: %d of %d, %s", i+1, len(jobs), job.Session.Title)

		copyID := firstNonEmpty(job.CopyID, RandomUUID())

		if err := writeAgyChat(ctx, root, copyID, job, backup); err != nil {
			results = append(results, WriteResult{Error: err.Error()})

			continue
		}

		results = append(results, WriteResult{CopyID: copyID})
	}

	return results, nil
}

func writeAgyChat(
	ctx context.Context,
	root string,
	copyID string,
	job ShareJob,
	backup *state.RunBackup,
) error {
	target := filepath.Join(root, "conversations", copyID+".db")
	if backup != nil {
		if err := backup.Save(target); err != nil {
			return err
		}
	}

	staged := target + ".tether"
	_ = os.Remove(staged)

	if err := createAgyDB(ctx, staged, copyID, job); err != nil {
		_ = os.Remove(staged)

		return err
	}

	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(target + suffix); err != nil && !os.IsNotExist(err) {
			return err
		}
	}

	if err := os.Rename(staged, target); err != nil {
		return err
	}

	return upsertAgySummary(ctx, root, agyCopySummary(root, copyID, job))
}

func createAgyDB(ctx context.Context, dbPath string, copyID string, job ShareJob) error {
	db, err := sqlite.OpenRW(dbPath)
	if err != nil {
		return err
	}

	defer func() { _ = db.Close() }()

	for _, stmt := range agySchema {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("create Antigravity chat: %w", err)
		}
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	defer func() { _ = tx.Rollback() }()

	if err := insertAgySteps(ctx, tx, copyID, job); err != nil {
		return fmt.Errorf("fill Antigravity chat: %w", err)
	}

	return tx.Commit()
}

func insertAgySteps(ctx context.Context, tx *sql.Tx, copyID string, job ShareJob) error {
	_, err := tx.ExecContext(
		ctx, "INSERT INTO trajectory_meta VALUES (?, ?, 4, 1)", RandomUUID(), copyID,
	)
	if err != nil {
		return err
	}

	uri := folderURI(job.Session.CWD)
	meta := wireBytes(1, wireText(1, uri), wireText(3, ""))
	meta = append(meta, wireTime(2, ParseISO(job.Texts[0].CreatedAt, EpochTime))...)
	meta = append(meta, wireText(3, RandomUUID())...)
	meta = append(meta, wireText(6, copyID)...)
	meta = append(meta, wireText(7, uri)...)
	meta = append(meta, wireNumber(25, 1)...)

	_, err = tx.ExecContext(ctx, "INSERT INTO trajectory_metadata_blob VALUES ('main', ?)", meta)
	if err != nil {
		return err
	}

	for idx, msg := range job.Texts {
		kind, stepMeta, payload := agyStepPayload(msg)

		_, err := tx.ExecContext(
			ctx,
			"INSERT INTO steps (idx, step_type, status, metadata, step_payload)"+
				" VALUES (?, ?, ?, ?, ?)",
			idx, kind, agyStepDone, stepMeta, payload,
		)
		if err != nil {
			return err
		}
	}

	return nil
}

func agyCopySummary(root string, copyID string, job ShareJob) AntigravitySummary {
	uris, _ := json.Marshal([]string{folderURI(job.Session.CWD)})
	lastInput, lastIndex := agyZeroTime, -1

	for idx, msg := range job.Texts {
		if msg.Role == "user" {
			lastInput = ParseISO(msg.CreatedAt, EpochTime).Format(agyTimeLayout)
			lastIndex = idx
		}
	}

	modified := ParseISO(job.Texts[len(job.Texts)-1].CreatedAt, EpochTime).Format(agyTimeLayout)

	return AntigravitySummary{
		ConversationID: copyID,
		RootDir:        root,
		RawRow: map[string]any{
			"conversation_id":            copyID,
			"title":                      job.Session.Title,
			"preview":                    job.Session.Title,
			"step_count":                 len(job.Texts),
			"last_modified_time":         modified,
			"workspace_uris":             string(uris),
			"status":                     "CASCADE_RUN_STATUS_IDLE",
			"last_user_input_time":       lastInput,
			"last_user_input_step_index": lastIndex,
		},
	}
}
