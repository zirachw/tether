package harness

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

type CodexPart struct {
	ID        string
	Messages  [][3]string
	EndsAfter int
}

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
		payload := map[string]any{
			"type":    "message",
			"role":    m[0],
			"id":      threadID + "-" + string(rune('a'+idx)),
			"content": []map[string]any{{"type": "output_text", "text": m[1]}},
		}
		if m[0] == "step" {
			payload = map[string]any{"type": "function_call", "name": "", "arguments": m[1]}
		}

		rec, _ := json.Marshal(map[string]any{
			"type":      "response_item",
			"timestamp": m[2],
			"payload":   payload,
		})
		lines = append(lines, string(rec))
	}

	target := filepath.Join(sessionsDir, "2026", "12", threadID+".jsonl")
	WriteFile(t, target, Dedent(lines...))

	return target
}

func WriteCodexParts(
	t *testing.T,
	sessionsDir string,
	threadID string,
	cwd string,
	parts []CodexPart,
) []string {
	t.Helper()

	var (
		base  map[string]any
		files []string
	)

	for idx, part := range parts {
		payload := map[string]any{"id": threadID, "cwd": cwd}
		if base != nil {
			payload["history_base"] = base
		}

		meta, _ := json.Marshal(map[string]any{"type": "session_meta", "payload": payload})
		lines := []string{string(meta)}

		for _, m := range part.Messages {
			rec, _ := json.Marshal(map[string]any{
				"type":      "response_item",
				"timestamp": m[2],
				"payload": map[string]any{
					"type":    "message",
					"role":    m[0],
					"content": []map[string]any{{"type": "output_text", "text": m[1]}},
				},
			})
			lines = append(lines, string(rec))
		}

		fileID := threadID
		if part.ID != threadID {
			fileID += "_" + part.ID
		}

		name := fmt.Sprintf("rollout-2026-12-%02dT10-00-00-%s.jsonl", idx+1, fileID)
		file := filepath.Join(sessionsDir, "2026", "12", name)
		WriteFile(t, file, strings.Join(lines, "\n")+"\n")
		files = append(files, file)

		kept := strings.Join(lines[:part.EndsAfter+1], "\n") + "\n"
		base = map[string]any{"thread_id": part.ID, "end_byte_offset": len(kept)}
	}

	return files
}
