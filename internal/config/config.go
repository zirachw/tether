package config

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/zirachw/tether/internal/paths"
)

type ExternalGate struct {
	Script string
	Args   []string
}

type CustomRule struct {
	Pattern string
	Reason  string
}

type CommandGateConfig struct {
	DenyNoVerify           bool
	DenyAIAttribution      bool
	CheckCommitSubject     bool
	AskOnPushAndPR         bool
	AskOnBroadGitAdd       bool
	AskOnPackageInstall    bool
	CheckGitAuthorIdentity bool
	ExtraDeny              []CustomRule
	ExtraAsk               []CustomRule
}

type HooksConfig struct {
	Profile       string
	CommandGate   CommandGateConfig
	PostEditGates []ExternalGate
	StopGates     []ExternalGate
}

type ModelsConfig struct {
	ClaudeDefault      string
	CodexDefault       string
	AntigravityDefault string
	KnownClaudeModels  []string
}

type SyncConfig struct {
	T3MatchSubfolders       bool
	ClaudeDesktopIncludeCLI bool
	ClaudeDesktopDays       int
	BackupKeep              int
}

type ChecksConfig struct {
	FileOrder         bool
	TestNaming        bool
	NoSleepTests      bool
	SafetyHygiene     bool
	CorePurity        bool
	MaxTestNameLength int
}

type TetherConfig struct {
	Hooks  HooksConfig
	Models ModelsConfig
	Sync   SyncConfig
	Checks ChecksConfig
}

const (
	ProfileOff    = "off"
	ProfileSafety = "safety"
	ProfileFull   = "full"
)

var (
	ValidHookProfiles = []string{ProfileOff, ProfileSafety, ProfileFull}

	DefaultClaudeModels = []string{
		"claude-opus-5-5",
		"claude-sonnet-5-5",
		"claude-haiku-5-5",
		"claude-fable-5-2",
		"claude-fable-5-1",
		"claude-fable-5",
		"claude-opus-5",
		"claude-opus-4-8",
		"claude-opus-4-7",
		"claude-opus-4-6",
		"claude-opus-4-5",
		"claude-sonnet-5",
		"claude-sonnet-4-6",
		"claude-haiku-4-5",
	}
)

func Default() TetherConfig {
	return TetherConfig{
		Hooks:  DefaultHooks(),
		Models: DefaultModels(),
		Sync:   DefaultSync(),
		Checks: DefaultChecks(),
	}
}

func DefaultHooks() HooksConfig {
	return HooksConfig{
		Profile: ProfileSafety,
		CommandGate: CommandGateConfig{
			DenyNoVerify:           true,
			DenyAIAttribution:      true,
			CheckCommitSubject:     true,
			AskOnPushAndPR:         true,
			AskOnBroadGitAdd:       true,
			AskOnPackageInstall:    true,
			CheckGitAuthorIdentity: true,
		},
	}
}

func DefaultModels() ModelsConfig {
	known := make([]string, len(DefaultClaudeModels))
	copy(known, DefaultClaudeModels)

	return ModelsConfig{
		ClaudeDefault:      "claude-opus-5-5",
		CodexDefault:       "gpt-6.3-astra",
		AntigravityDefault: "gemini-4-neon-high",
		KnownClaudeModels:  known,
	}
}

func DefaultSync() SyncConfig {
	return SyncConfig{
		T3MatchSubfolders:       true,
		ClaudeDesktopIncludeCLI: false,
		ClaudeDesktopDays:       30,
		BackupKeep:              5,
	}
}

func DefaultChecks() ChecksConfig {
	return ChecksConfig{
		FileOrder:         true,
		TestNaming:        true,
		NoSleepTests:      true,
		SafetyHygiene:     true,
		CorePurity:        true,
		MaxTestNameLength: 50,
	}
}

func IsValidHookProfile(profile string) bool {
	return profile == ProfileOff || profile == ProfileSafety || profile == ProfileFull
}

func ReadTOMLDict(filePath string) map[string]any {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return map[string]any{}
	}

	text := strings.TrimPrefix(string(raw), "\ufeff")

	var out map[string]any
	if _, err := toml.Decode(text, &out); err != nil || out == nil {
		return map[string]any{}
	}

	return out
}

func ValidateTOML(text string) error {
	var out map[string]any

	_, err := toml.Decode(strings.TrimPrefix(text, "\ufeff"), &out)

	return err
}

func Load(configPath string) TetherConfig {
	target := configPath
	if target == "" {
		target = filepath.Join(paths.DefaultTetherHome(), "config.toml")
	}

	raw := ReadTOMLDict(target)
	if len(raw) == 0 {
		return Default()
	}

	hooksRaw := raw
	if section, ok := raw["hooks"].(map[string]any); ok {
		hooksRaw = section
	}

	return TetherConfig{
		Hooks:  ParseHooks(hooksRaw),
		Models: ParseModels(raw["models"]),
		Sync:   ParseSync(raw["sync"]),
		Checks: ParseChecks(raw["checks"]),
	}
}

func LoadHooks(configPath string) HooksConfig {
	return Load(configPath).Hooks
}

func ParseHooks(raw any) HooksConfig {
	cfg := DefaultHooks()

	section, ok := raw.(map[string]any)
	if !ok {
		return cfg
	}

	if profile, ok := section["profile"].(string); ok && IsValidHookProfile(profile) {
		cfg.Profile = profile
	}

	if cg, ok := section["command_gate"].(map[string]any); ok {
		cfg.CommandGate.DenyNoVerify = boolOr(cg, "deny_no_verify", true)
		cfg.CommandGate.DenyAIAttribution = boolOr(cg, "deny_ai_attribution", true)
		cfg.CommandGate.CheckCommitSubject = boolOr(cg, "check_commit_subject", true)
		cfg.CommandGate.AskOnPushAndPR = boolOr(cg, "ask_on_push_and_pr", true)
		cfg.CommandGate.AskOnBroadGitAdd = boolOr(cg, "ask_on_broad_git_add", true)
		cfg.CommandGate.AskOnPackageInstall = boolOr(cg, "ask_on_package_install", true)
		cfg.CommandGate.CheckGitAuthorIdentity = boolOr(cg, "check_git_author_identity", true)
		cfg.CommandGate.ExtraDeny = parseCustomRules(cg["extra_deny"])
		cfg.CommandGate.ExtraAsk = parseCustomRules(cg["extra_ask"])
	}

	cfg.PostEditGates = parseExternalGates(section["post_edit_gates"])
	cfg.StopGates = parseExternalGates(section["stop_gates"])

	return cfg
}

func ParseModels(raw any) ModelsConfig {
	cfg := DefaultModels()

	section, ok := raw.(map[string]any)
	if !ok {
		return cfg
	}

	if v, ok := section["claude_default"].(string); ok && v != "" {
		cfg.ClaudeDefault = v
	}

	if v, ok := section["codex_default"].(string); ok && v != "" {
		cfg.CodexDefault = v
	}

	if v, ok := section["antigravity_default"].(string); ok && v != "" {
		cfg.AntigravityDefault = v
	}

	if items, ok := section["known_claude_models"].([]any); ok && len(items) > 0 {
		var known []string

		for _, item := range items {
			if s, ok := item.(string); ok && s != "" {
				known = append(known, s)
			}
		}

		if len(known) > 0 {
			cfg.KnownClaudeModels = known
		}
	}

	return cfg
}

func ParseSync(raw any) SyncConfig {
	cfg := DefaultSync()

	section, ok := raw.(map[string]any)
	if !ok {
		return cfg
	}

	cfg.T3MatchSubfolders = boolOr(section, "t3_match_subfolders", true)
	cfg.ClaudeDesktopIncludeCLI = boolOr(section, "claude_desktop_include_cli", false)
	cfg.ClaudeDesktopDays = intOr(section, "claude_desktop_days", 30)
	cfg.BackupKeep = intOr(section, "backup_keep", 5)

	return cfg
}

func ParseChecks(raw any) ChecksConfig {
	cfg := DefaultChecks()

	section, ok := raw.(map[string]any)
	if !ok {
		return cfg
	}

	cfg.FileOrder = boolOr(section, "file_order", true)
	cfg.TestNaming = boolOr(section, "test_naming", true)
	cfg.NoSleepTests = boolOr(section, "no_sleep_tests", true)
	cfg.SafetyHygiene = boolOr(section, "safety_hygiene", true)
	cfg.CorePurity = boolOr(section, "core_purity", true)
	cfg.MaxTestNameLength = intOr(section, "max_test_name_length", 50)

	return cfg
}

func parseCustomRules(raw any) []CustomRule {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}

	var rules []CustomRule

	for _, item := range items {
		switch val := item.(type) {
		case map[string]any:
			pat, _ := val["pattern"].(string)
			reason, _ := val["reason"].(string)

			if pat != "" && reason != "" {
				rules = append(rules, CustomRule{Pattern: pat, Reason: reason})
			}
		case []any:
			if len(val) == 2 {
				pat, _ := val[0].(string)
				reason, _ := val[1].(string)

				if pat != "" && reason != "" {
					rules = append(rules, CustomRule{Pattern: pat, Reason: reason})
				}
			}
		}
	}

	return rules
}

func parseExternalGates(raw any) []ExternalGate {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}

	var gates []ExternalGate

	for _, item := range items {
		switch val := item.(type) {
		case string:
			if trimmed := strings.TrimSpace(val); trimmed != "" {
				gates = append(gates, ExternalGate{Script: trimmed, Args: []string{"--hook"}})
			}
		case map[string]any:
			script, _ := val["script"].(string)
			if script == "" {
				continue
			}

			args := []string{"--hook"}
			if rawArgs, ok := val["args"].([]any); ok {
				args = make([]string, 0, len(rawArgs))

				for _, a := range rawArgs {
					if s, ok := a.(string); ok {
						args = append(args, s)
					}
				}
			}

			gates = append(gates, ExternalGate{Script: script, Args: args})
		}
	}

	return gates
}

func boolOr(m map[string]any, key string, fallback bool) bool {
	if v, ok := m[key].(bool); ok {
		return v
	}

	return fallback
}

func intOr(m map[string]any, key string, fallback int) int {
	switch v := m[key].(type) {
	case int64:
		return int(v)
	case int:
		return v
	case float64:
		return int(v)
	default:
		return fallback
	}
}
