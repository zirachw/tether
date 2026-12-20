package rules_test

import (
	"path/filepath"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestPathsResolveForWindowsMacAndLinux(t *testing.T) {
	winEnv := map[string]string{
		"APPDATA":      `C:\Users\demo\AppData\Roaming`,
		"LOCALAPPDATA": `C:\Users\demo\AppData\Local`,
	}

	win, err := harness.PathsFor("Windows", winEnv, `C:\Users\demo`)
	if err != nil {
		t.Fatalf("windows paths: %v", err)
	}

	wantClaude := filepath.Join(`C:\Users\demo\AppData\Roaming`, "Claude")
	if win.ClaudeDesktopData != wantClaude {
		t.Errorf("ClaudeDesktopData = %q, want %q", win.ClaudeDesktopData, wantClaude)
	}

	wantState := filepath.Join(`C:\Users\demo\AppData\Local`, "tether")
	if win.StateDir != wantState {
		t.Errorf("StateDir = %q, want %q", win.StateDir, wantState)
	}

	mac, err := harness.PathsFor("Darwin", map[string]string{}, "/Users/demo")
	if err != nil {
		t.Fatalf("darwin paths: %v", err)
	}

	if mac.T3DB() != filepath.Join("/Users/demo", ".t3", "userdata", "statev2.sqlite") {
		t.Errorf("unexpected mac T3DB: %q", mac.T3DB())
	}

	linEnv := map[string]string{"XDG_CONFIG_HOME": "/tmp/cfg"}

	lin, err := harness.PathsFor("Linux", linEnv, "/home/demo")
	if err != nil {
		t.Fatalf("linux paths: %v", err)
	}

	wantAgents := filepath.Join("/tmp/cfg", "opencode", "AGENTS.md")
	if lin.OpenCodeAgents() != wantAgents {
		t.Errorf("OpenCodeAgents = %q, want %q", lin.OpenCodeAgents(), wantAgents)
	}

	gotNorm := harness.NormalizeFSPath("C:/Users/Demo/Repo/", "Windows")
	if gotNorm != `c:\users\demo\repo` {
		t.Errorf("NormalizeFSPath = %q", gotNorm)
	}
}
