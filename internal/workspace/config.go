package workspace

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/zirachw/tether"
	"github.com/zirachw/tether/internal/config"
	"github.com/zirachw/tether/internal/hooks"
	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/state"
)

type configSyncer struct {
	paths    paths.Paths
	preview  bool
	backup   *state.RunBackup
	changed  []string
	warnings []string
}

const (
	antigravityRuleLimit = 23800
	antigravityRuleLink  = "@[Global Convention]("
	antigravityGroup     = "tether-gates"
	blockStart           = "<!-- tether:start, managed by tether config -->"
	blockEnd             = "<!-- tether:end -->"
	hookManifestFile     = "hook-sync.json"
	ownHookMarker        = "hook command-gate"
	legacyHookMarker     = "from tether.hooks."
)

var (
	templateFiles = []string{
		"convention.md",
		"compact.md",
		"lessons/habits.md",
		"config.toml",
		"skills.toml",
		"mcp.json",
	}

	blockRe = regexp.MustCompile(
		`(?s)` + regexp.QuoteMeta(blockStart) + `.*?` + regexp.QuoteMeta(blockEnd),
	)
)

func InitTetherHome(p paths.Paths, preview bool) ([]string, error) {
	var created []string

	for _, name := range templateFiles {
		dst := filepath.Join(p.TetherHome, name)
		if _, err := os.Stat(dst); err == nil {
			continue
		}

		// Starter cards never join a folder that already holds own cards.
		dir := filepath.Dir(dst)
		if dir != p.TetherHome && (state.IsDir(dir) || state.IsFile(dir+".md")) {
			continue
		}

		data, err := fs.ReadFile(tether.TemplatesFS, "templates/"+name)
		if err != nil {
			continue
		}

		created = append(created, dst)

		if !preview {
			if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
				return created, fmt.Errorf("create tether home: %w", err)
			}

			if err := os.WriteFile(dst, data, 0o600); err != nil {
				return created, fmt.Errorf("write template %s: %w", name, err)
			}
		}
	}

	if !preview {
		if err := os.MkdirAll(p.TetherPrivateSkills(), 0o750); err != nil {
			return created, fmt.Errorf("create private skills dir: %w", err)
		}

		if err := os.MkdirAll(p.TetherPublicSkills(), 0o750); err != nil {
			return created, fmt.Errorf("create public skills dir: %w", err)
		}
	}

	return created, nil
}

func RenderGuidance(harnessLabel string, p paths.Paths, useAtImport bool) string {
	conv := filepath.Join(p.TetherHome, "convention.md")
	compact := filepath.Join(p.TetherHome, "compact.md")
	machine := filepath.Join(p.TetherHome, "machine.md")
	hasMachine := state.IsFile(machine)

	lines := []string{
		"# Global Guidance",
		"",
		fmt.Sprintf("These instructions load in every %s session.", harnessLabel),
		"",
		"## Convention",
		"",
	}

	if useAtImport {
		lines = append(lines,
			"Follow the global convention below in every project.",
			"",
			"@"+filepath.ToSlash(conv),
		)

		if hasMachine {
			lines = append(lines, "@"+filepath.ToSlash(machine))
		}
	} else {
		lines = append(lines, fmt.Sprintf(
			"Read `%s` in full before the first action of a session and follow every rule in it.",
			conv,
		))

		if hasMachine {
			msg := fmt.Sprintf("Read `%s` for local machine tool and workspace rules.", machine)
			lines = append(lines, "", msg)
		}
	}

	lines = append(lines,
		"",
		"When a project has its own convention file,"+
			" read it in full and let it override the global file.",
		"",
		fmt.Sprintf(
			"Copy `%s` to the project's uncommitted `private/compact.md`"+
				" at project start without overwriting.",
			compact,
		),
		"",
	)

	return strings.Join(lines, "\n")
}

func RenderAntigravityRule(p paths.Paths) string {
	conv := filepath.Join(p.TetherHome, "convention.md")

	target := filepath.ToSlash(conv)
	if p.TetherHome == filepath.Join(p.Home, ".tether") {
		target = "~/.tether/convention.md"
	}

	return "---\n" +
		"trigger: always_on\n" +
		"description: \"Global engineering, git, testing, and writing convention.\"\n" +
		"---\n\n" +
		antigravityRuleLink + target + ")\n"
}

func MergeGuidance(current string, guidance string) string {
	newline := "\n"
	if strings.Contains(current, "\r\n") {
		newline = "\r\n"
	}

	plain := strings.ReplaceAll(strings.TrimSpace(guidance), "\n", newline)
	block := blockStart + newline + plain + newline + blockEnd

	if loc := blockRe.FindStringIndex(current); loc != nil {
		return current[:loc[0]] + block + current[loc[1]:]
	}

	// Guidance from before the markers existed is replaced in place instead of doubled.
	if strings.Contains(current, plain) {
		return strings.Replace(current, plain, block, 1)
	}

	if strings.TrimSpace(current) == "" {
		return block + newline
	}

	return strings.TrimRight(current, "\r\n") + newline + newline + block + newline
}

func tetherHookCmd(subcommand string, flag string) string {
	exe, err := os.Executable()
	if err != nil {
		exe = "tether"
	}

	return fmt.Sprintf(`"%s" hook %s %s`, filepath.ToSlash(exe), subcommand, flag)
}

func gateEntries(gates []config.ExternalGate, tetherHome string) []map[string]any {
	var entries []map[string]any

	for _, gate := range gates {
		argv := hooks.ResolveGateCommand(gate, tetherHome)
		if len(argv) == 0 {
			continue
		}

		parts := make([]string, 0, len(argv))
		for idx, arg := range argv {
			needsQuote := strings.Contains(arg, " ") ||
				strings.Contains(arg, "/") || strings.Contains(arg, `\`)
			if idx < 2 && needsQuote {
				parts = append(parts, fmt.Sprintf(`"%s"`, filepath.ToSlash(arg)))
			} else {
				parts = append(parts, arg)
			}
		}

		entries = append(entries, map[string]any{
			"type":    "command",
			"command": strings.TrimSpace(strings.Join(parts, " ")),
		})
	}

	return entries
}

func buildClaudeCodexHooks(
	profile string,
	gates config.HooksConfig,
	tetherHome string,
) map[string]any {
	if profile == config.ProfileOff {
		return map[string]any{}
	}

	out := map[string]any{
		"PreToolUse": []any{
			map[string]any{
				"matcher": "Bash|PowerShell",
				"hooks": []any{
					map[string]any{
						"type":    "command",
						"command": tetherHookCmd("command-gate", "--hook"),
					},
				},
			},
		},
	}

	if profile == config.ProfileFull {
		if post := gateEntries(gates.PostEditGates, tetherHome); len(post) > 0 {
			out["PostToolUse"] = []any{
				map[string]any{"matcher": "Edit|Write", "hooks": toAnySlice(post)},
			}
		}

		if stop := gateEntries(gates.StopGates, tetherHome); len(stop) > 0 {
			out["Stop"] = []any{map[string]any{"hooks": toAnySlice(stop)}}
		}
	}

	return out
}

func buildAntigravityHooks(profile string) map[string]any {
	if profile == config.ProfileOff {
		return map[string]any{}
	}

	group := map[string]any{
		"PreToolUse": []any{
			map[string]any{
				"matcher": "run_command",
				"hooks": []any{
					map[string]any{
						"type":    "command",
						"command": tetherHookCmd("antigravity", "--pre-command"),
						"timeout": 15,
					},
				},
			},
		},
	}

	if profile == config.ProfileFull {
		group["PostToolUse"] = []any{
			map[string]any{
				"matcher": "write_file|edit_file",
				"hooks": []any{
					map[string]any{
						"type":    "command",
						"command": tetherHookCmd("antigravity", "--post-edit"),
						"timeout": 30,
					},
				},
			},
		}
		group["Stop"] = []any{
			map[string]any{
				"hooks": []any{
					map[string]any{
						"type":    "command",
						"command": tetherHookCmd("antigravity", "--stop"),
						"timeout": 15,
					},
				},
			},
		}
	}

	return map[string]any{antigravityGroup: group}
}

func mergeHooks(
	current map[string]any,
	wanted map[string]any,
	previous map[string]bool,
) (map[string]any, map[string]bool) {
	merged := stripManagedHooks(current, previous)
	written := appendWantedHooks(merged, wanted)

	return merged, written
}

func isManagedHook(hook any, previous map[string]bool) bool {
	m, ok := hook.(map[string]any)
	if !ok {
		return false
	}

	cmd, _ := m["command"].(string)

	return strings.Contains(cmd, ownHookMarker) ||
		strings.Contains(cmd, legacyHookMarker) ||
		previous[cmd]
}

func stripManagedHooks(current map[string]any, previous map[string]bool) map[string]any {
	merged := map[string]any{}

	for event, rawGroups := range current {
		groups, ok := rawGroups.([]any)
		if !ok {
			merged[event] = rawGroups

			continue
		}

		kept := stripManagedGroups(groups, previous)
		if len(kept) > 0 || len(groups) == 0 {
			merged[event] = kept
		}
	}

	return merged
}

func stripManagedGroups(groups []any, previous map[string]bool) []any {
	var kept []any

	for _, rawGroup := range groups {
		group, ok := rawGroup.(map[string]any)
		if !ok {
			kept = append(kept, rawGroup)

			continue
		}

		rawHooks, hasHooks := group["hooks"].([]any)
		if !hasHooks {
			kept = append(kept, group)

			continue
		}

		var own []any

		for _, h := range rawHooks {
			if !isManagedHook(h, previous) {
				own = append(own, h)
			}
		}

		if len(own) == len(rawHooks) {
			kept = append(kept, group)
		} else if len(own) > 0 {
			clone := cloneMap(group)
			clone["hooks"] = own
			kept = append(kept, clone)
		}
	}

	return kept
}

func appendWantedHooks(merged map[string]any, wanted map[string]any) map[string]bool {
	written := map[string]bool{}

	for event, rawGroups := range wanted {
		groups, ok := rawGroups.([]any)
		if !ok {
			continue
		}

		present, _ := merged[event].([]any)
		ownCmds := collectHookCommands(present)

		for _, rawGroup := range groups {
			group, ok := rawGroup.(map[string]any)
			if !ok {
				continue
			}

			added := filterNewHooks(group, ownCmds, written)
			if len(added) > 0 {
				clone := cloneMap(group)
				clone["hooks"] = added
				present = append(present, clone)
				merged[event] = present
			}
		}
	}

	return written
}

func collectHookCommands(groups []any) map[string]bool {
	cmds := map[string]bool{}

	for _, rawGroup := range groups {
		group, ok := rawGroup.(map[string]any)
		if !ok {
			continue
		}

		rawHooks, _ := group["hooks"].([]any)
		for _, h := range rawHooks {
			if hm, ok := h.(map[string]any); ok {
				if cmd, ok := hm["command"].(string); ok {
					cmds[cmd] = true
				}
			}
		}
	}

	return cmds
}

func filterNewHooks(
	group map[string]any,
	ownCmds map[string]bool,
	written map[string]bool,
) []any {
	rawHooks, _ := group["hooks"].([]any)

	var added []any

	for _, h := range rawHooks {
		hm, ok := h.(map[string]any)
		if !ok {
			continue
		}

		cmd, _ := hm["command"].(string)
		if !ownCmds[cmd] {
			added = append(added, hm)
			written[cmd] = true
		}
	}

	return added
}

func (s *configSyncer) write(target string, content string) error {
	s.changed = append(s.changed, target)

	if s.preview {
		return nil
	}

	if err := s.backup.Save(target); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return fmt.Errorf("create dir for %s: %w", target, err)
	}

	return os.WriteFile(target, []byte(content), 0o600)
}

func (s *configSyncer) read(target string) (string, bool) {
	raw, err := os.ReadFile(target)
	if err != nil {
		if os.IsNotExist(err) {
			return "", true
		}

		msg := fmt.Sprintf("%s could not be read, so it was left alone.", target)
		s.warnings = append(s.warnings, msg)

		return "", false
	}

	if !utf8.Valid(raw) {
		msg := fmt.Sprintf("%s is not UTF-8 text, so it was left alone.", target)
		s.warnings = append(s.warnings, msg)

		return "", false
	}

	return string(raw), true
}

func (s *configSyncer) syncRules(target string, guidance string) error {
	current, ok := s.read(target)
	if !ok {
		return nil
	}

	merged := MergeGuidance(current, guidance)
	if merged != current {
		return s.write(target, merged)
	}

	return nil
}

func (s *configSyncer) syncOwnedRule(target string, content string) error {
	current, ok := s.read(target)
	if !ok || current == content {
		return nil
	}

	if current != "" && !strings.Contains(current, antigravityRuleLink) {
		msg := fmt.Sprintf("%s is your own rule, so it was left alone.", target)
		s.warnings = append(s.warnings, msg)

		return nil
	}

	return s.write(target, content)
}

func (s *configSyncer) syncJSON(target string, mergeFn func(map[string]any)) error {
	text, ok := s.read(target)
	if !ok {
		return nil
	}

	data := map[string]any{}
	trimmed := strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))

	if trimmed != "" {
		if err := json.Unmarshal([]byte(trimmed), &data); err != nil || data == nil {
			msg := fmt.Sprintf("%s is not a JSON object, so it was left alone.", target)
			s.warnings = append(s.warnings, msg)

			return nil
		}
	}

	before, _ := json.Marshal(data)

	mergeFn(data)

	after, _ := json.Marshal(data)
	if string(after) == string(before) {
		return nil
	}

	pretty, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}

	return s.write(target, string(pretty)+"\n")
}

func SyncConfigs(p paths.Paths, hookProfile string, preview bool) ([]string, []string, error) {
	if !config.IsValidHookProfile(hookProfile) {
		return nil, nil, fmt.Errorf(
			"unsupported hook profile %q: choose from %s",
			hookProfile, strings.Join(config.ValidHookProfiles, ", "),
		)
	}

	cfg := config.Load(p.TetherConfig())
	syncer := &configSyncer{
		paths:   p,
		preview: preview,
		backup:  state.NewRunBackup(p.Home, p.BackupsDir(), "config", cfg.Sync.BackupKeep),
	}

	if !syncer.checkConventionFile(filepath.Join(p.TetherHome, "convention.md")) {
		return syncer.changed, syncer.warnings, nil
	}

	if err := syncer.moveOldLessons(p.TetherLessons()); err != nil {
		return syncer.changed, syncer.warnings, err
	}

	manifestPath := filepath.Join(p.StateDir, hookManifestFile)
	managed := loadStringSetMap(manifestPath)

	names, err := syncer.syncInstalledGuidance(p)
	if err != nil {
		return syncer.changed, syncer.warnings, err
	}

	if err := syncer.syncAllHooks(p, hookProfile, cfg.Hooks, names, managed); err != nil {
		return syncer.changed, syncer.warnings, err
	}

	if !preview {
		if err := saveStringSetMap(manifestPath, managed); err != nil {
			return syncer.changed, syncer.warnings, err
		}
	}

	return syncer.changed, syncer.warnings, nil
}

func (s *configSyncer) checkConventionFile(conv string) bool {
	info, err := os.Stat(conv)
	if err != nil || info.IsDir() {
		s.warnings = append(s.warnings, fmt.Sprintf("Missing %s. Run `init-config` first.", conv))

		return false
	}

	if info.Size() > antigravityRuleLimit {
		s.warnings = append(s.warnings, fmt.Sprintf(
			"%s is %d bytes, over Antigravity's %d-byte inline cap.",
			conv, info.Size(), antigravityRuleLimit,
		))
	}

	return true
}

func (s *configSyncer) moveOldLessons(folder string) error {
	old := folder + ".md"
	if !state.IsFile(old) {
		return nil
	}

	target := filepath.Join(folder, filepath.Base(old))
	if state.Exists(target) {
		msg := fmt.Sprintf("%s is no longer read, and %s already exists.", old, target)
		s.warnings = append(s.warnings, msg)

		return nil
	}

	s.changed = append(s.changed, target)

	if s.preview {
		return nil
	}

	if err := s.backup.Save(old); err != nil {
		return err
	}

	if err := os.MkdirAll(folder, 0o750); err != nil {
		return fmt.Errorf("create lessons folder: %w", err)
	}

	if err := os.Rename(old, target); err != nil {
		return fmt.Errorf("move old lessons: %w", err)
	}

	return nil
}

func (s *configSyncer) syncInstalledGuidance(p paths.Paths) (map[string]bool, error) {
	names := map[string]bool{}

	for _, h := range InstalledHarnesses(p) {
		names[h.Name] = true
		guidance := RenderGuidance(h.Label, p, h.Name == "claude")

		if err := s.syncRules(h.Rules, guidance); err != nil {
			return names, err
		}
	}

	return names, nil
}

func (s *configSyncer) syncAllHooks(
	p paths.Paths,
	hookProfile string,
	hooksCfg config.HooksConfig,
	names map[string]bool,
	managed map[string]map[string]bool,
) error {
	sharedHooks := buildClaudeCodexHooks(hookProfile, hooksCfg, p.TetherHome)
	agyHooks := buildAntigravityHooks(hookProfile)

	if names["claude"] {
		merger := sharedHookMerger("claude", sharedHooks, managed)
		if err := s.syncJSON(p.ClaudeSettings(), merger); err != nil {
			return err
		}
	}

	if names["codex"] {
		merger := sharedHookMerger("codex", sharedHooks, managed)
		if err := s.syncJSON(p.CodexHooks(), merger); err != nil {
			return err
		}
	}

	mergeAgy := antigravityHookMerger(agyHooks)

	if names["antigravity"] {
		rulePath := filepath.Join(p.GeminiRules(), "convention.md")
		if err := s.syncOwnedRule(rulePath, RenderAntigravityRule(p)); err != nil {
			return err
		}

		if err := s.syncJSON(p.GeminiHooks(), mergeAgy); err != nil {
			return err
		}
	}

	for _, folder := range p.T3AntigravityProfiles() {
		if err := s.syncJSON(filepath.Join(folder, "config", "hooks.json"), mergeAgy); err != nil {
			return err
		}
	}

	return nil
}

func sharedHookMerger(
	name string,
	sharedHooks map[string]any,
	managed map[string]map[string]bool,
) func(map[string]any) {
	return func(data map[string]any) {
		current, _ := data["hooks"].(map[string]any)
		if current == nil {
			current = map[string]any{}
		}

		merged, written := mergeHooks(current, sharedHooks, managed[name])
		managed[name] = written

		if len(merged) > 0 {
			data["hooks"] = merged
		} else if len(current) > 0 {
			delete(data, "hooks")
		}
	}
}

func antigravityHookMerger(agyHooks map[string]any) func(map[string]any) {
	return func(data map[string]any) {
		if len(agyHooks) > 0 {
			for k, v := range agyHooks {
				data[k] = v
			}

			return
		}

		delete(data, antigravityGroup)
	}
}

func loadStringSetMap(filePath string) map[string]map[string]bool {
	raw := state.ReadJSONDict(filePath)
	out := make(map[string]map[string]bool, len(raw))

	for k, v := range raw {
		items, ok := v.([]any)
		if !ok {
			continue
		}

		set := make(map[string]bool, len(items))
		for _, item := range items {
			if s, ok := item.(string); ok {
				set[s] = true
			}
		}

		out[k] = set
	}

	return out
}

func saveStringSetMap(filePath string, values map[string]map[string]bool) error {
	out := make(map[string][]string, len(values))

	for k, set := range values {
		list := make([]string, 0, len(set))
		for item := range set {
			list = append(list, item)
		}

		sort.Strings(list)
		out[k] = list
	}

	return state.WriteJSONFile(filePath, out)
}

func cloneMap(src map[string]any) map[string]any {
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}

	return dst
}

func toAnySlice(items []map[string]any) []any {
	out := make([]any, len(items))
	for i, item := range items {
		out[i] = item
	}

	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	slices.Sort(keys)

	return keys
}
