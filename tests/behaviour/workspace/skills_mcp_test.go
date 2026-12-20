package workspace_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestSkillsAndMCPSyncKeepUnmanagedEntries(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths

	if _, err := harness.InitTetherHome(p, false); err != nil {
		t.Fatalf("init: %v", err)
	}

	for _, dir := range []string{p.ClaudeHome, p.CodexHome} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
	}

	skillFile := filepath.Join(p.TetherPrivateSkills(), "writing", "SKILL.md")
	harness.WriteFile(t, skillFile, "# Writing\n")

	skillActions, err := harness.SyncSkills(p, false, false)
	if err != nil || len(skillActions) < 2 {
		t.Fatalf("SyncSkills: err=%v actions=%+v", err, skillActions)
	}

	mcpBody := harness.Dedent(
		"{",
		`  "servers": {`,
		`    "docs": {`,
		`      "command": "npx",`,
		`      "args": ["-y", "docs"],`,
		`      "env": {"API_KEY": "${API_KEY}"}`,
		"    }",
		"  }",
		"}",
	)
	harness.WriteFile(t, p.TetherMCP(), mcpBody)
	harness.WriteFile(t, p.CodexConfig(), "[mcp_servers.mine]\ncommand = \"own\"\n")

	mcpRes, err := harness.SyncMCP(p, false)
	if err != nil || len(mcpRes) < 2 {
		t.Fatalf("SyncMCP: err=%v res=%+v", err, mcpRes)
	}

	codexTOML, err := os.ReadFile(p.CodexConfig())
	if err != nil {
		t.Fatalf("read codex config: %v", err)
	}

	if !strings.Contains(string(codexTOML), "[mcp_servers.mine]") ||
		!strings.Contains(string(codexTOML), "[mcp_servers.docs]") {
		t.Errorf("codex config missing unmanaged or managed server:\n%s", string(codexTOML))
	}
}
