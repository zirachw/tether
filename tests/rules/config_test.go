package rules_test

import (
	"path/filepath"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestConfigLoadsDefaultsAndOverrides(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.toml")
	def := harness.LoadConfig(missing)

	if def.Hooks.Profile != "safety" {
		t.Errorf("default profile = %q, want safety", def.Hooks.Profile)
	}

	if def.Models.ClaudeDefault != "claude-opus-5-5" || def.Models.CodexDefault != "gpt-6.3-astra" {
		t.Errorf("unexpected default models: %+v", def.Models)
	}

	custom := filepath.Join(t.TempDir(), "config.toml")
	body := harness.Dedent(
		"[hooks]",
		`profile = "full"`,
		"",
		"[hooks.command_gate]",
		"deny_no_verify = false",
		"",
		"[sync]",
		"backup_keep = 9",
		"",
		"[checks]",
		"max_test_name_length = 42",
	)
	harness.WriteFile(t, custom, body)

	loaded := harness.LoadConfig(custom)
	if loaded.Hooks.Profile != "full" || loaded.Hooks.CommandGate.DenyNoVerify {
		t.Errorf("unexpected hooks config: %+v", loaded.Hooks)
	}

	if loaded.Sync.BackupKeep != 9 || loaded.Checks.MaxTestNameLength != 42 {
		t.Errorf("unexpected sync/checks config: %+v %+v", loaded.Sync, loaded.Checks)
	}
}
