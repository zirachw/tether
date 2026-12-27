package harnesses

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/state"
	"github.com/zirachw/tether/internal/system"
)

func CollectDeletedClaudeIDs(p paths.Paths) map[string]bool {
	deleted := map[string]bool{}

	for _, root := range []string{p.ClaudeSessions(), p.GatewaySessions()} {
		if !state.IsDir(root) {
			continue
		}

		pattern := filepath.Join(root, "*", "*", "deleted_*")
		matches, _ := filepath.Glob(pattern)

		for _, marker := range matches {
			deleted[strings.TrimPrefix(filepath.Base(marker), "deleted_")] = true
		}
	}

	return deleted
}

func CollectClaudeChats(p paths.Paths) []ClaudeChat {
	chats := map[string]*ClaudeChat{}
	newest := map[string]claudeEntryRank{}

	for _, root := range []string{p.ClaudeSessions(), p.GatewaySessions()} {
		matches, _ := filepath.Glob(filepath.Join(root, "*", "*", "local_*.json"))
		for _, item := range matches {
			entry := readSidebarEntry(item)
			if entry == nil || entry.Recovered() {
				continue
			}

			name := filepath.Base(item)

			chat, ok := chats[name]
			if !ok {
				chat = &ClaudeChat{}
				chats[name] = chat
			}

			chat.IDs = append(chat.IDs, entry.TranscriptIDs()...)
			rank := readClaudeEntryActivity(item)

			if prev, exists := newest[name]; !exists || !rankGreater(prev, rank) {
				newest[name] = rank
				title, _ := entry.Data["title"].(string)
				title = strings.TrimSpace(title)

				if slices.Contains(ClaudeGenericTitles, title) {
					chat.Title = ""
				} else {
					chat.Title = title
				}
			}
		}
	}

	out := make([]ClaudeChat, 0, len(chats))
	for _, chat := range chats {
		out = append(out, *chat)
	}

	return out
}

func CollectClaudeFolders(p paths.Paths) map[string]string {
	folders := map[string]string{}
	newest := map[string]claudeEntryRank{}

	for _, root := range []string{p.ClaudeSessions(), p.GatewaySessions()} {
		matches, _ := filepath.Glob(filepath.Join(root, "*", "*", "local_*.json"))
		for _, item := range matches {
			entry := readSidebarEntry(item)
			if entry == nil {
				continue
			}

			id, _ := entry.Data["cliSessionId"].(string)
			folder, _ := entry.Data["cwd"].(string)
			rank := readClaudeEntryActivity(item)

			if prev, ok := newest[id]; folder == "" || (ok && rankGreater(prev, rank)) {
				continue
			}

			newest[id] = rank
			folders[id] = paths.PlainPath(folder)
		}
	}

	return folders
}

func SetClaudeEntryStates(
	p paths.Paths,
	states map[string]ClaudeEntryState,
	backup *state.RunBackup,
) error {
	for _, root := range []string{p.ClaudeSessions(), p.GatewaySessions()} {
		matches, _ := filepath.Glob(filepath.Join(root, "*", "*", "local_*.json"))
		for _, item := range matches {
			entry := readSidebarEntry(item)
			if entry == nil {
				continue
			}

			id, _ := entry.Data["cliSessionId"].(string)
			archived, _ := entry.Data["isArchived"].(bool)
			title, _ := entry.Data["title"].(string)
			wanted, ok := states[id]

			if ok && wanted.Title == "" {
				wanted.Title = title
			}

			if !ok || (archived == wanted.Archived && title == wanted.Title) {
				continue
			}

			entry.Data["isArchived"] = wanted.Archived
			entry.Data["title"] = wanted.Title

			encoded, err := encodeCompactJSON(entry.Data)
			if err != nil {
				return err
			}

			if err := backup.Save(item); err != nil {
				return err
			}

			if err := os.WriteFile(item, encoded, 0o600); err != nil {
				return err
			}
		}
	}

	return nil
}

func CollectArchivedClaudeIDs(p paths.Paths) map[string]bool {
	archived := map[string]bool{}

	for _, root := range []string{p.ClaudeSessions(), p.GatewaySessions()} {
		if !state.IsDir(root) {
			continue
		}

		matches, _ := filepath.Glob(filepath.Join(root, "*", "*", "local_*.json"))
		for _, item := range matches {
			entry := readSidebarEntry(item)
			if entry == nil {
				continue
			}

			if isArch, _ := entry.Data["isArchived"].(bool); isArch {
				for _, sid := range ReadClaudeEntrySessionIDs(item) {
					archived[sid] = true
				}
			}
		}
	}

	return archived
}

func ReadClaudeEntrySessionIDs(path string) []string {
	entry := readSidebarEntry(path)
	if entry == nil {
		return nil
	}

	var ids []string

	seen := map[string]bool{}

	for _, key := range []string{"cliSessionId", "lastAssistantCliSessionId", "sessionId"} {
		if val, ok := entry.Data[key].(string); ok && val != "" && !seen[val] {
			ids = append(ids, val)
			seen[val] = true
		}
	}

	if prior, ok := entry.Data["priorCliSessionIds"].([]any); ok {
		for _, raw := range prior {
			if val, ok := raw.(string); ok && val != "" && !seen[val] {
				ids = append(ids, val)
				seen[val] = true
			}
		}
	}

	return ids
}

func ReadClaudeTranscriptIDs(path string) []string {
	var out []string

	for _, item := range ReadClaudeEntrySessionIDs(path) {
		if !strings.HasPrefix(item, "local_") {
			out = append(out, item)
		}
	}

	return out
}

func DefaultClaudeSource(p paths.Paths, sys system.Adapter) string {
	var leaves []string

	for _, root := range []string{p.ClaudeSessions(), p.GatewaySessions()} {
		if !state.IsDir(root) {
			continue
		}

		for _, leaf := range listClaudeLeaves(root, "") {
			if !sys.IsLink(leaf) {
				leaves = append(leaves, leaf)
			}
		}
	}

	if len(leaves) == 0 {
		return ""
	}

	best := leaves[0]
	bestCount := countLocalJSON(best)

	for _, leaf := range leaves[1:] {
		if n := countLocalJSON(leaf); n > bestCount {
			best = leaf
			bestCount = n
		}
	}

	return best
}

func readSidebarEntry(path string) *SidebarEntry {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})

	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil || data == nil {
		return nil
	}

	return &SidebarEntry{Data: data, File: path}
}

func readClaudeEntryActivity(path string) claudeEntryRank {
	var mtime int64
	if info, err := os.Stat(path); err == nil {
		mtime = info.ModTime().UnixNano()
	}

	var act int64
	if entry := readSidebarEntry(path); entry != nil {
		act = toInt64(entry.Data["lastActivityAt"])
	}

	return claudeEntryRank{activity: act, mtime: mtime}
}

func rankGreater(a claudeEntryRank, b claudeEntryRank) bool {
	if a.activity != b.activity {
		return a.activity > b.activity
	}

	return a.mtime > b.mtime
}

func deletedMarkersIn(dir string) map[string]bool {
	out := map[string]bool{}
	markers, _ := filepath.Glob(filepath.Join(dir, "deleted_*"))

	for _, m := range markers {
		out[strings.TrimPrefix(filepath.Base(m), "deleted_")] = true
	}

	return out
}

func countLocalJSON(dir string) int {
	files, _ := filepath.Glob(filepath.Join(dir, "local_*.json"))

	return len(files)
}
