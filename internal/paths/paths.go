package paths

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

type Paths struct {
	SystemName            string
	Home                  string
	TetherHome            string
	StateDir              string
	ClaudeHome            string
	ClaudeDesktopData     string
	ClaudeGatewayData     string
	CodexHome             string
	GeminiHome            string
	AntigravityExtraRoots []string
	T3Userdata            string
	OpenCodeConfigDir     string
	OpenCodeDataDir       string
}

const (
	t3ProviderDir     = "providers"
	t3AntigravityDir  = "antigravity"
	antigravityACPDir = "antigravity-acp"
	windowsSystemName = "Windows"
	darwinSystemName  = "Darwin"
	linuxSystemName   = "Linux"
)

func For(systemName string, env map[string]string, home string) (Paths, error) {
	targetOS := systemName
	if targetOS == "" {
		targetOS = CurrentSystemName()
	}

	userHome, err := resolveHomeDir(home)
	if err != nil {
		return Paths{}, err
	}

	envOr := makeEnvLookup(env)
	geminiHome := filepath.Join(userHome, ".gemini")
	t3Userdata := filepath.Join(userHome, ".t3", "userdata")

	if t3Home := envOr("T3CODE_HOME", ""); t3Home != "" {
		t3Userdata = filepath.Join(t3Home, "userdata")
	}

	xdgConfig := envOr("XDG_CONFIG_HOME", filepath.Join(userHome, ".config"))
	xdgData := envOr("XDG_DATA_HOME", filepath.Join(userHome, ".local", "share"))

	base := Paths{
		SystemName: targetOS,
		Home:       userHome,
		TetherHome: envOr("TETHER_HOME", filepath.Join(userHome, ".tether")),
		ClaudeHome: envOr("CLAUDE_CONFIG_DIR", filepath.Join(userHome, ".claude")),
		CodexHome:  envOr("CODEX_HOME", filepath.Join(userHome, ".codex")),
		GeminiHome: geminiHome,
		AntigravityExtraRoots: []string{
			filepath.Join(geminiHome, "antigravity-cli"),
			filepath.Join(geminiHome, "antigravity-ide"),
			filepath.Join(userHome, ".config", "antigravity"),
		},
		T3Userdata:        t3Userdata,
		OpenCodeConfigDir: envOr("OPENCODE_CONFIG_DIR", filepath.Join(xdgConfig, "opencode")),
		OpenCodeDataDir:   filepath.Join(xdgData, "opencode"),
	}

	return applyOSPaths(base, userHome, xdgConfig, envOr)
}

func resolveHomeDir(home string) (string, error) {
	if home != "" {
		return home, nil
	}

	resolved, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}

	return resolved, nil
}

func makeEnvLookup(env map[string]string) func(string, string) string {
	return func(key string, fallback string) string {
		val := os.Getenv(key)
		if env != nil {
			val = env[key]
		}

		if val != "" {
			return val
		}

		return fallback
	}
}

func applyOSPaths(
	base Paths,
	userHome string,
	xdgConfig string,
	envOr func(string, string) string,
) (Paths, error) {
	switch base.SystemName {
	case windowsSystemName:
		roaming := envOr("APPDATA", filepath.Join(userHome, "AppData", "Roaming"))
		local := envOr("LOCALAPPDATA", filepath.Join(userHome, "AppData", "Local"))
		base.StateDir = filepath.Join(local, "tether")
		base.ClaudeDesktopData = filepath.Join(roaming, "Claude")
		base.ClaudeGatewayData = filepath.Join(local, "Claude-3p")

		return base, nil
	case darwinSystemName:
		support := filepath.Join(userHome, "Library", "Application Support")
		base.StateDir = filepath.Join(support, "tether")
		base.ClaudeDesktopData = filepath.Join(support, "Claude")
		base.ClaudeGatewayData = filepath.Join(support, "Claude-3p")

		return base, nil
	case linuxSystemName:
		xdgState := envOr("XDG_STATE_HOME", filepath.Join(userHome, ".local", "state"))
		base.StateDir = filepath.Join(xdgState, "tether")
		base.ClaudeDesktopData = filepath.Join(xdgConfig, "Claude")
		base.ClaudeGatewayData = filepath.Join(xdgConfig, "Claude-3p")

		return base, nil
	default:
		return Paths{}, fmt.Errorf(
			"unsupported OS %q: Windows, macOS, and Linux are supported", base.SystemName,
		)
	}
}

func CurrentSystemName() string {
	switch runtime.GOOS {
	case "windows":
		return windowsSystemName
	case "darwin":
		return darwinSystemName
	case "linux":
		return linuxSystemName
	default:
		return runtime.GOOS
	}
}

func DefaultTetherHome() string {
	if val := os.Getenv("TETHER_HOME"); val != "" {
		return val
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return ".tether"
	}

	return filepath.Join(home, ".tether")
}

func (p Paths) TetherSkills() string        { return filepath.Join(p.TetherHome, "skills") }
func (p Paths) TetherPrivateSkills() string { return filepath.Join(p.TetherSkills(), "private") }
func (p Paths) TetherPublicSkills() string  { return filepath.Join(p.TetherSkills(), "public") }
func (p Paths) TetherConfig() string        { return filepath.Join(p.TetherHome, "config.toml") }
func (p Paths) TetherSkillsCatalog() string { return filepath.Join(p.TetherHome, "skills.toml") }
func (p Paths) TetherMCP() string           { return filepath.Join(p.TetherHome, "mcp.json") }
func (p Paths) TetherLessons() string       { return filepath.Join(p.TetherHome, "lessons") }
func (p Paths) ClaudeProjects() string      { return filepath.Join(p.ClaudeHome, "projects") }
func (p Paths) ClaudeSkills() string        { return filepath.Join(p.ClaudeHome, "skills") }
func (p Paths) ClaudeSettings() string      { return filepath.Join(p.ClaudeHome, "settings.json") }
func (p Paths) ClaudeMCP() string           { return filepath.Join(p.Home, ".claude.json") }
func (p Paths) ClaudeSessions() string {
	return filepath.Join(p.ClaudeDesktopData, "claude-code-sessions")
}

func (p Paths) GatewaySessions() string {
	return filepath.Join(p.ClaudeGatewayData, "claude-code-sessions")
}
func (p Paths) CodexSessions() string { return filepath.Join(p.CodexHome, "sessions") }
func (p Paths) CodexStateDB() string  { return filepath.Join(p.CodexHome, "state_5.sqlite") }
func (p Paths) CodexSkills() string   { return filepath.Join(p.CodexHome, "skills") }
func (p Paths) CodexHooks() string    { return filepath.Join(p.CodexHome, "hooks.json") }
func (p Paths) CodexConfig() string   { return filepath.Join(p.CodexHome, "config.toml") }
func (p Paths) GeminiConfig() string  { return filepath.Join(p.GeminiHome, "config") }
func (p Paths) GeminiRules() string   { return filepath.Join(p.GeminiConfig(), "rules") }
func (p Paths) GeminiSkills() string  { return filepath.Join(p.GeminiConfig(), "skills") }
func (p Paths) GeminiHooks() string   { return filepath.Join(p.GeminiConfig(), "hooks.json") }
func (p Paths) GeminiMCP() string {
	return filepath.Join(p.GeminiConfig(), "mcp_config.json")
}
func (p Paths) AntigravityData() string { return filepath.Join(p.GeminiHome, "antigravity") }
func (p Paths) OpenCodeAgents() string  { return filepath.Join(p.OpenCodeConfigDir, "AGENTS.md") }
func (p Paths) OpenCodeSkills() string  { return filepath.Join(p.OpenCodeConfigDir, "skills") }
func (p Paths) OpenCodeDB() string      { return filepath.Join(p.OpenCodeDataDir, "opencode.db") }
func (p Paths) T3DB() string            { return filepath.Join(p.T3Userdata, "statev2.sqlite") }
func (p Paths) T3Backups() string       { return filepath.Join(p.T3Userdata, "backups") }
func (p Paths) T3AntigravityRoot() string {
	return filepath.Join(p.T3Userdata, t3ProviderDir, t3AntigravityDir)
}
func (p Paths) BackupsDir() string { return filepath.Join(p.StateDir, "backups") }

func (p Paths) OpenCodeConfig() string {
	jsonc := filepath.Join(p.OpenCodeConfigDir, "opencode.jsonc")
	if info, err := os.Stat(jsonc); err == nil && !info.IsDir() {
		return jsonc
	}

	return filepath.Join(p.OpenCodeConfigDir, "opencode.json")
}

func (p Paths) T3AntigravityProfiles() []string {
	entries, err := os.ReadDir(p.T3AntigravityRoot())
	if err != nil {
		return nil
	}

	var dirs []string

	for _, entry := range entries {
		if entry.IsDir() {
			dirs = append(dirs, filepath.Join(p.T3AntigravityRoot(), entry.Name()))
		}
	}

	sort.Strings(dirs)

	return dirs
}

func (p Paths) T3AntigravityACPDirs() []string {
	var dirs []string

	for _, profile := range p.T3AntigravityProfiles() {
		acp := filepath.Join(profile, antigravityACPDir)
		if info, err := os.Stat(acp); err == nil && info.IsDir() {
			dirs = append(dirs, acp)
		}
	}

	return dirs
}

// NearestFolder returns the folder itself or the closest parent inside home that still exists.
func NearestFolder(folder string, home string) string {
	for current := filepath.Clean(folder); ; current = filepath.Dir(current) {
		rel, err := filepath.Rel(home, current)
		if err != nil || strings.HasPrefix(rel, "..") {
			return ""
		}

		if info, err := os.Stat(current); err == nil && info.IsDir() {
			return current
		}
	}
}

func NormalizeFSPath(raw string, systemName string) string {
	targetOS := systemName
	if targetOS == "" {
		targetOS = CurrentSystemName()
	}

	cleaned := strings.TrimSpace(raw)

	if targetOS == windowsSystemName {
		cleaned = strings.ReplaceAll(cleaned, "/", "\\")
		cleaned = cleanWindowsPath(cleaned)

		return strings.ToLower(cleaned)
	}

	norm := path.Clean(strings.ReplaceAll(cleaned, "\\", "/"))
	if targetOS == darwinSystemName {
		return strings.ToLower(norm)
	}

	return norm
}

func cleanWindowsPath(raw string) string {
	if raw == "" {
		return "."
	}

	prefix, tail, done := splitWindowsPrefix(PlainPath(raw))
	if done {
		return prefix
	}

	cleaned := strings.ReplaceAll(path.Clean(tail), "/", `\`)
	if prefix == "" {
		return cleaned
	}

	if cleaned == "." {
		return prefix
	}

	if !strings.HasPrefix(cleaned, `\`) {
		cleaned = `\` + cleaned
	}

	return prefix + cleaned
}

func splitWindowsPrefix(rest string) (string, string, bool) {
	if strings.HasPrefix(rest, `\\`) {
		parts := strings.SplitN(rest[2:], `\`, 3)
		if len(parts) < 2 {
			return "", strings.ReplaceAll(rest, `\`, "/"), false
		}

		prefix := `\\` + parts[0] + `\` + parts[1]
		if len(parts) == 2 {
			return prefix, "", true
		}

		return prefix, "/" + strings.ReplaceAll(parts[2], `\`, "/"), false
	}

	if len(rest) >= 2 && rest[1] == ':' {
		return rest[:2], strings.ReplaceAll(rest[2:], `\`, "/"), false
	}

	return "", strings.ReplaceAll(rest, `\`, "/"), false
}

func URIToPath(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}

	if !strings.HasPrefix(text, "file://") {
		return text
	}

	parsed, err := url.Parse(text)
	if err != nil {
		return text
	}

	decoded, err := url.PathUnescape(parsed.Path)
	if err != nil {
		decoded = parsed.Path
	}

	if len(decoded) >= 3 && decoded[0] == '/' && decoded[2] == ':' {
		return strings.ReplaceAll(decoded[1:], "/", `\`)
	}

	return decoded
}

func PlainPath(raw string) string {
	text := strings.TrimSpace(raw)

	if strings.HasPrefix(text, `\\?\UNC\`) {
		return `\\` + text[8:]
	}

	return strings.TrimPrefix(text, `\\?\`)
}
