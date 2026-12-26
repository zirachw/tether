package harness

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zirachw/tether/internal/harnesses"
	"github.com/zirachw/tether/internal/system"
)

type (
	ClaudeSyncAction = harnesses.ClaudeSyncAction
)

func SyncClaudeDesktop(
	ctx context.Context,
	p Paths,
	sys system.Adapter,
	preview bool,
	includeCLI bool,
	days int,
	approved map[string]bool,
) ([]ClaudeSyncAction, error) {
	return harnesses.SyncClaudeDesktop(ctx, p, sys, preview, includeCLI, days, approved, nil)
}

func WriteClaudeTranscript(
	t *testing.T,
	projectsDir string,
	slug string,
	sessionID string,
	cwd string,
	title string,
	messages [][3]string,
) string {
	t.Helper()

	var lines []string

	if title != "" {
		b, _ := json.Marshal(map[string]any{
			"type": "custom-title", "customTitle": title, "sessionId": sessionID,
		})
		lines = append(lines, string(b))
	}

	for idx, m := range messages {
		role, text, ts := m[0], m[1], m[2]

		var payload any = map[string]any{"role": role, "content": text}

		if role == "assistant" {
			payload = map[string]any{
				"role":    "assistant",
				"model":   "claude-opus-5-5",
				"content": []map[string]any{{"type": "text", "text": text}},
			}
		}

		b, _ := json.Marshal(map[string]any{
			"type":       role,
			"entrypoint": "claude-desktop",
			"cwd":        cwd,
			"sessionId":  sessionID,
			"uuid":       sessionID + "-m-" + string(rune('a'+idx)),
			"timestamp":  ts,
			"message":    payload,
		})

		if mode, queued := strings.CutPrefix(role, "queued "); queued {
			b, _ = json.Marshal(map[string]any{
				"type":      "attachment",
				"sessionId": sessionID,
				"uuid":      sessionID + "-m-" + string(rune('a'+idx)),
				"timestamp": ts,
				"attachment": map[string]any{
					"type": "queued_command", "commandMode": mode, "prompt": text,
				},
			})
		}

		lines = append(lines, string(b))
	}

	target := filepath.Join(projectsDir, slug, sessionID+".jsonl")
	WriteFile(t, target, Dedent(lines...))

	return target
}
