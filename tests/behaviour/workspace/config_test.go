package workspace_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestInitKeepsOwnLessonsFolder(t *testing.T) {
	p := harness.NewEnv(t).Paths
	starter := filepath.Join(p.TetherLessons(), "habits.md")

	if _, err := harness.InitTetherHome(p, false); err != nil {
		t.Fatalf("InitTetherHome: %v", err)
	}

	if !harness.FileExists(starter) {
		t.Fatalf("want starter cards in a new home at %s", starter)
	}

	if err := os.Rename(starter, filepath.Join(p.TetherLessons(), "own.md")); err != nil {
		t.Fatalf("rename starter cards: %v", err)
	}

	if _, err := harness.InitTetherHome(p, false); err != nil {
		t.Fatalf("second InitTetherHome: %v", err)
	}

	if harness.FileExists(starter) {
		t.Errorf("starter cards came back beside own cards at %s", starter)
	}
}

func TestConfigMovesOldLessonsFile(t *testing.T) {
	p := harness.NewEnv(t).Paths
	old := p.TetherLessons() + ".md"
	moved := filepath.Join(p.TetherLessons(), "lessons.md")
	cards := "## L01 Own card\n"
	harness.WriteFile(t, old, cards)

	if _, err := harness.InitTetherHome(p, false); err != nil {
		t.Fatalf("InitTetherHome: %v", err)
	}

	for _, preview := range []bool{true, false} {
		changed, _, err := harness.SyncConfigs(p, "safety", preview)
		if err != nil || !slices.Contains(changed, moved) {
			t.Fatalf("SyncConfigs(preview=%t): err=%v changed=%v", preview, err, changed)
		}

		if harness.FileExists(old) != preview {
			t.Fatalf("preview=%t, old file exists: %t", preview, !preview)
		}
	}

	text, err := os.ReadFile(moved)
	if err != nil || string(text) != cards {
		t.Errorf("want own cards in %s, got %q (%v)", moved, text, err)
	}

	if starter := filepath.Join(p.TetherLessons(), "habits.md"); harness.FileExists(starter) {
		t.Errorf("starter cards joined own cards at %s", starter)
	}

	harness.WriteFile(t, old, "## L02 Later card\n")

	_, warnings, err := harness.SyncConfigs(p, "safety", false)
	if err != nil || len(warnings) != 1 || !harness.FileExists(old) {
		t.Errorf("want a second old file kept with a warning, got %v (%v)", warnings, err)
	}
}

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
