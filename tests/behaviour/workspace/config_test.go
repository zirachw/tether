package workspace_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestInitAndConfigPreserveUserRules(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths

	created, err := harness.InitTetherHome(p, false)
	if err != nil || len(created) == 0 {
		t.Fatalf("InitTetherHome: %v (%d)", err, len(created))
	}

	ownRule := "# My Custom Rules\n\nKeep this.\n"
	harness.WriteFile(t, filepath.Join(p.ClaudeHome, "CLAUDE.md"), ownRule)

	if err := os.MkdirAll(p.CodexHome, 0o750); err != nil {
		t.Fatalf("mkdir codex: %v", err)
	}

	if err := os.MkdirAll(p.GeminiHome, 0o750); err != nil {
		t.Fatalf("mkdir gemini: %v", err)
	}

	changed, warnings, err := harness.SyncConfigs(p, "safety", false)
	if err != nil || len(warnings) != 0 || len(changed) == 0 {
		t.Fatalf("SyncConfigs: err=%v warnings=%v changed=%d", err, warnings, len(changed))
	}

	rawClaude, err := os.ReadFile(filepath.Join(p.ClaudeHome, "CLAUDE.md"))
	if err != nil {
		t.Fatalf("read CLAUDE.md: %v", err)
	}

	text := string(rawClaude)
	if !strings.HasPrefix(text, ownRule) || !strings.Contains(text, ".tether/convention.md") {
		t.Errorf("CLAUDE.md lost own rule or guidance: %s", text)
	}
}
