package workspace

import (
	"os"
	"path/filepath"

	"github.com/zirachw/tether/internal/paths"
)

type Harness struct {
	Name      string
	Label     string
	Home      string
	Skills    string
	MCP       string
	Rules     string
	MCPKey    string
	MCPFormat string
	EnvStyle  string
}

func AllHarnesses(p paths.Paths) []Harness {
	return []Harness{
		{
			Name:      "claude",
			Label:     "Claude Code",
			Home:      p.ClaudeHome,
			Rules:     filepath.Join(p.ClaudeHome, "CLAUDE.md"),
			Skills:    p.ClaudeSkills(),
			MCP:       p.ClaudeMCP(),
			MCPKey:    "mcpServers",
			MCPFormat: "standard",
			EnvStyle:  "${%s}",
		},
		{
			Name:      "codex",
			Label:     "Codex",
			Home:      p.CodexHome,
			Rules:     filepath.Join(p.CodexHome, "AGENTS.md"),
			Skills:    p.CodexSkills(),
			MCP:       p.CodexConfig(),
			MCPKey:    "mcpServers",
			MCPFormat: "codex",
			EnvStyle:  "${%s}",
		},
		{
			Name:      "antigravity",
			Label:     "Antigravity",
			Home:      p.GeminiHome,
			Rules:     filepath.Join(p.GeminiHome, "AGENTS.md"),
			Skills:    p.GeminiSkills(),
			MCP:       p.GeminiMCP(),
			MCPKey:    "mcpServers",
			MCPFormat: "standard",
			EnvStyle:  "${%s}",
		},
		{
			Name:      "opencode",
			Label:     "OpenCode",
			Home:      p.OpenCodeConfigDir,
			Rules:     p.OpenCodeAgents(),
			Skills:    p.OpenCodeSkills(),
			MCP:       p.OpenCodeConfig(),
			MCPKey:    "mcp",
			MCPFormat: "opencode",
			EnvStyle:  "{env:%s}",
		},
	}
}

func InstalledHarnesses(p paths.Paths) []Harness {
	var found []Harness

	for _, h := range AllHarnesses(p) {
		if info, err := os.Stat(h.Home); err == nil && info.IsDir() {
			found = append(found, h)
		}
	}

	return found
}
