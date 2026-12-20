package harness

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func WriteCodexRollout(
	t *testing.T,
	sessionsDir string,
	threadID string,
	cwd string,
	messages [][3]string,
) string {
	t.Helper()

	meta, _ := json.Marshal(map[string]any{
		"type":      "session_meta",
		"timestamp": messages[0][2],
		"payload":   map[string]any{"id": threadID, "cwd": cwd},
	})
	lines := []string{string(meta)}

	for idx, m := range messages {
		rec, _ := json.Marshal(map[string]any{
			"type":      "response_item",
			"timestamp": m[2],
			"payload": map[string]any{
				"type":    "message",
				"role":    m[0],
				"id":      threadID + "-" + string(rune('a'+idx)),
				"content": []map[string]any{{"type": "output_text", "text": m[1]}},
			},
		})
		lines = append(lines, string(rec))
	}

	target := filepath.Join(sessionsDir, "2026", "12", threadID+".jsonl")
	WriteFile(t, target, Dedent(lines...))

	return target
}
