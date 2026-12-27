package harnesses

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/sqlite"
	"github.com/zirachw/tether/internal/state"
)

type codexLine struct {
	Type    string `json:"type"`
	Payload struct {
		Type      string `json:"type"`
		Role      string `json:"role"`
		Timestamp string `json:"timestamp"`
	} `json:"payload"`
}

var codexLineTimeRe = regexp.MustCompile(`^\{"timestamp":"[^"]*"`)

// Codex dates every imported message with the moment of the import.
func dateCodexCopy(
	ctx context.Context,
	p paths.Paths,
	copyID string,
	texts []RenderedMessage,
	backup *state.RunBackup,
) error {
	db, err := sqlite.OpenRW(p.CodexStateDB())
	if err != nil {
		return err
	}

	defer func() { _ = db.Close() }()

	var history string

	row := db.QueryRowContext(ctx, "SELECT rollout_path FROM threads WHERE id = ?", copyID)
	if err := row.Scan(&history); err != nil {
		return err
	}

	history = paths.PlainPath(history)

	name, err := filepath.Rel(p.CodexHome, history)
	if err != nil {
		return err
	}

	// The path comes from a database, so nothing outside the folder of Codex is written
	home, err := os.OpenRoot(p.CodexHome)
	if err != nil {
		return err
	}

	defer func() { _ = home.Close() }()

	raw, err := home.ReadFile(name)
	if err != nil {
		return err
	}

	times := RisingTimes(texts)

	dated, ok := dateCodexLines(strings.Split(string(raw), "\n"), times)
	if !ok {
		return nil
	}

	if dated != string(raw) {
		if err := backup.Save(history); err != nil {
			return err
		}

		if err := home.WriteFile(name, []byte(dated), 0o600); err != nil {
			return err
		}
	}

	first := ParseISO(times[0], EpochTime)
	last := ParseISO(times[len(times)-1], EpochTime)
	_ = home.Chtimes(name, last, last)

	return dateCodexRow(ctx, db, copyID, first, last)
}

func dateCodexLines(lines []string, times []string) (string, bool) {
	kinds := make([]codexLine, len(lines))
	found := 0

	for i, line := range lines {
		_ = json.Unmarshal([]byte(line), &kinds[i])

		if isCodexMessage(kinds[i]) {
			found++
		}
	}

	if found != len(times) || found == 0 {
		return "", false
	}

	next := 0

	for i, kind := range kinds {
		if lines[i] == "" {
			continue
		}

		at := max(next-1, 0)
		if isCodexMessage(kind) || opensCodexMessage(kinds, i) {
			at = min(next, len(times)-1)
		}

		if isCodexMessage(kind) {
			next++
		}

		lines[i] = codexLineTimeRe.ReplaceAllLiteralString(
			lines[i], `{"timestamp":"`+times[at]+`"`,
		)

		if kind.Type == "session_meta" && kind.Payload.Timestamp != "" {
			lines[i] = strings.Replace(
				lines[i], `"timestamp":"`+kind.Payload.Timestamp+`"`,
				`"timestamp":"`+times[at]+`"`, 1,
			)
		}
	}

	return strings.Join(lines, "\n"), true
}

func dateCodexRow(
	ctx context.Context,
	db *sql.DB,
	copyID string,
	first time.Time,
	last time.Time,
) error {
	if _, err := db.ExecContext(
		ctx, "UPDATE threads SET created_at = ?, updated_at = ? WHERE id = ?",
		first.Unix(), last.Unix(), copyID,
	); err != nil {
		return err
	}

	// Only newer versions of Codex have these columns
	_, _ = db.ExecContext(
		ctx, "UPDATE threads SET created_at_ms = ?, updated_at_ms = ? WHERE id = ?",
		first.UnixMilli(), last.UnixMilli(), copyID,
	)
	_, _ = db.ExecContext(
		ctx, "UPDATE threads SET recency_at = ?, recency_at_ms = ? WHERE id = ?",
		last.Unix(), last.UnixMilli(), copyID,
	)

	return nil
}

func isCodexMessage(line codexLine) bool {
	return line.Type == "response_item" && line.Payload.Type == "message" &&
		(line.Payload.Role == "user" || line.Payload.Role == "assistant")
}

// Codex announces a message with one or two events before the message itself.
func opensCodexMessage(lines []codexLine, at int) bool {
	for i := at; i < len(lines); i++ {
		if isCodexMessage(lines[i]) {
			return true
		}

		kind := lines[i].Payload.Type
		if kind != "task_started" && kind != "user_message" && kind != "agent_message" {
			return false
		}
	}

	return false
}
