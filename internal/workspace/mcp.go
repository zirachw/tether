package workspace

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/zirachw/tether/internal/config"
	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/state"
)

type MCPServer struct {
	Name    string
	Command string
	Args    []string
	Env     map[string]string
	URL     string
	Headers map[string]string
}

type MCPSyncResult struct {
	Harness string
	Path    string
	Status  string
	Detail  string
}

const (
	managedTOMLStart = "# >>> tether:mcp:start"
	managedTOMLEnd   = "# <<< tether:mcp:end"
	mcpManifestFile  = "mcp-sync.json"
)

var (
	envReferenceRe   = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	jsoncLineComment = regexp.MustCompile(`(?m)^\s*//.*$`)
	jsoncTrailComma  = regexp.MustCompile(`,(\s*[}\]])`)
	bareTOMLKeyRe    = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	managedTOMLBlock = regexp.MustCompile(
		`(?s)\n?` + regexp.QuoteMeta(managedTOMLStart) +
			`.*?` + regexp.QuoteMeta(managedTOMLEnd) + `\n?`,
	)
)

func loadJSONTolerant(filePath string) (map[string]any, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, nil
		}

		return nil, err
	}

	trimmed := strings.TrimSpace(strings.TrimPrefix(string(raw), "\ufeff"))
	if trimmed == "" {
		return map[string]any{}, nil
	}

	noComments := jsoncLineComment.ReplaceAllString(trimmed, "")
	cleaned := jsoncTrailComma.ReplaceAllString(noComments, "$1")

	var data map[string]any
	if err := json.Unmarshal([]byte(cleaned), &data); err != nil {
		return nil, fmt.Errorf("parse JSON %s: %w", filePath, err)
	}

	if data == nil {
		return map[string]any{}, nil
	}

	return data, nil
}

func LoadCanonicalMCP(filePath string) map[string]MCPServer {
	data, err := loadJSONTolerant(filePath)
	if err != nil {
		return map[string]MCPServer{}
	}

	rawServers, ok := data["servers"].(map[string]any)
	if !ok {
		return map[string]MCPServer{}
	}

	servers := map[string]MCPServer{}

	for _, name := range sortedKeys(rawServers) {
		cfg, ok := rawServers[name].(map[string]any)
		if !ok {
			continue
		}

		if enabled, ok := cfg["enabled"].(bool); ok && !enabled {
			continue
		}

		cmd, _ := cfg["command"].(string)
		rawURL, _ := cfg["url"].(string)

		if cmd == "" && rawURL == "" {
			continue
		}

		var args []string

		if rawArgs, ok := cfg["args"].([]any); ok {
			for _, a := range rawArgs {
				if s, ok := a.(string); ok {
					args = append(args, s)
				}
			}
		}

		servers[name] = MCPServer{
			Name:    name,
			Command: cmd,
			Args:    args,
			Env:     toStringMap(cfg["env"]),
			URL:     rawURL,
			Headers: toStringMap(cfg["headers"]),
		}
	}

	return servers
}

func renderEnv(srv MCPServer, style string) MCPServer {
	sub := func(text string) string {
		return envReferenceRe.ReplaceAllStringFunc(text, func(match string) string {
			name := envReferenceRe.FindStringSubmatch(match)[1]

			return fmt.Sprintf(style, name)
		})
	}

	args := make([]string, len(srv.Args))
	for i, a := range srv.Args {
		args[i] = sub(a)
	}

	env := make(map[string]string, len(srv.Env))
	for k, v := range srv.Env {
		env[k] = sub(v)
	}

	headers := make(map[string]string, len(srv.Headers))
	for k, v := range srv.Headers {
		headers[k] = sub(v)
	}

	return MCPServer{
		Name:    srv.Name,
		Command: sub(srv.Command),
		Args:    args,
		Env:     env,
		URL:     sub(srv.URL),
		Headers: headers,
	}
}

func toJSONEntry(srv MCPServer, mcpFormat string) map[string]any {
	isOpenCode := mcpFormat == "opencode"

	if srv.URL != "" {
		kind := "http"
		if isOpenCode {
			kind = "remote"
		}

		entry := map[string]any{"type": kind, "url": srv.URL}
		if len(srv.Headers) > 0 {
			entry["headers"] = srv.Headers
		}

		return entry
	}

	var entry map[string]any

	if isOpenCode {
		cmd := append([]string{srv.Command}, srv.Args...)
		entry = map[string]any{"type": "local", "command": cmd}
	} else {
		args := srv.Args
		if args == nil {
			args = []string{}
		}

		entry = map[string]any{"command": srv.Command, "args": args}
	}

	if len(srv.Env) > 0 {
		key := "env"
		if isOpenCode {
			key = "environment"
		}

		entry[key] = srv.Env
	}

	return entry
}

func tomlString(v string) string {
	b, _ := json.Marshal(v)

	return string(b)
}

func tomlKey(key string) string {
	if bareTOMLKeyRe.MatchString(key) {
		return key
	}

	return tomlString(key)
}

func tomlInlineTable(values map[string]string) string {
	keys := sortedKeys(values)
	pairs := make([]string, len(keys))

	for i, k := range keys {
		pairs[i] = fmt.Sprintf("%s = %s", tomlKey(k), tomlString(values[k]))
	}

	return "{ " + strings.Join(pairs, ", ") + " }"
}

// Codex does not expand ${NAME}, so each secret is passed by the name of its variable instead.
func renderCodexRemote(srv MCPServer) []string {
	lines := []string{"url = " + tomlString(srv.URL)}
	plain := map[string]string{}
	fromEnv := map[string]string{}

	for _, key := range sortedKeys(srv.Headers) {
		val := srv.Headers[key]
		if strings.EqualFold(key, "authorization") && strings.HasPrefix(val, "Bearer ") {
			token := strings.TrimPrefix(val, "Bearer ")

			match := envReferenceRe.FindStringSubmatch(token)
			if match != nil && match[0] == token {
				lines = append(lines, "bearer_token_env_var = "+tomlString(match[1]))

				continue
			}
		}

		if match := envReferenceRe.FindStringSubmatch(val); match != nil && match[0] == val {
			fromEnv[key] = match[1]
		} else {
			plain[key] = val
		}
	}

	if len(plain) > 0 {
		lines = append(lines, "http_headers = "+tomlInlineTable(plain))
	}

	if len(fromEnv) > 0 {
		lines = append(lines, "env_http_headers = "+tomlInlineTable(fromEnv))
	}

	return lines
}

func renderCodexLocal(srv MCPServer) []string {
	args := make([]string, len(srv.Args))
	for i, a := range srv.Args {
		args[i] = tomlString(a)
	}

	lines := []string{
		"command = " + tomlString(srv.Command),
		"args = [" + strings.Join(args, ", ") + "]",
	}

	var forwarded []string

	plain := map[string]string{}

	for _, key := range sortedKeys(srv.Env) {
		val := srv.Env[key]
		if val == "${"+key+"}" {
			forwarded = append(forwarded, tomlString(key))
		} else {
			plain[key] = val
		}
	}

	if len(forwarded) > 0 {
		lines = append(lines, "env_vars = ["+strings.Join(forwarded, ", ")+"]")
	}

	if len(plain) > 0 {
		lines = append(lines, "env = "+tomlInlineTable(plain))
	}

	return lines
}

func unsupportedCodexNames(srv MCPServer) []string {
	var rendered []string
	if srv.URL != "" {
		rendered = renderCodexRemote(srv)
	} else {
		rendered = renderCodexLocal(srv)
	}

	found := map[string]bool{}
	for _, match := range envReferenceRe.FindAllStringSubmatch(strings.Join(rendered, "\n"), -1) {
		found[match[1]] = true
	}

	return sortedKeys(found)
}

func renderCodexTOMLBlock(servers map[string]MCPServer) string {
	lines := []string{managedTOMLStart}

	for _, name := range sortedKeys(servers) {
		srv := servers[name]
		lines = append(lines, fmt.Sprintf("[mcp_servers.%s]", tomlKey(name)))

		if srv.URL != "" {
			lines = append(lines, renderCodexRemote(srv)...)
		} else {
			lines = append(lines, renderCodexLocal(srv)...)
		}

		lines = append(lines, "")
	}

	lines = append(lines, managedTOMLEnd)

	return strings.Join(lines, "\n") + "\n"
}

func syncJSONTarget(
	h Harness,
	servers map[string]MCPServer,
	managed map[string]map[string]bool,
	preview bool,
	backup *state.RunBackup,
) (MCPSyncResult, error) {
	existing, err := loadJSONTolerant(h.MCP)
	if err != nil {
		return MCPSyncResult{}, err
	}

	currentMap, _ := existing[h.MCPKey].(map[string]any)
	updatedMap := cloneMap(currentMap)

	for known := range managed[h.Name] {
		delete(updatedMap, known)
	}

	written := map[string]bool{}

	for _, name := range sortedKeys(servers) {
		if _, exists := updatedMap[name]; exists {
			continue
		}

		written[name] = true
		updatedMap[name] = toJSONEntry(renderEnv(servers[name], h.EnvStyle), h.MCPFormat)
	}

	managed[h.Name] = written
	skipped := len(servers) - len(written)
	note := fmt.Sprintf("%d managed", len(written))

	if skipped > 0 {
		note += fmt.Sprintf(", %d unmanaged kept", skipped)
	}

	beforeJSON, _ := json.Marshal(currentMap)
	afterJSON, _ := json.Marshal(updatedMap)

	if (len(currentMap) == 0 && len(updatedMap) == 0) || string(beforeJSON) == string(afterJSON) {
		return MCPSyncResult{Harness: h.Name, Path: h.MCP, Status: "unchanged", Detail: note}, nil
	}

	existing[h.MCPKey] = updatedMap

	if !preview {
		if err := backup.Save(h.MCP); err != nil {
			return MCPSyncResult{}, err
		}

		if err := state.WriteJSONFile(h.MCP, existing); err != nil {
			return MCPSyncResult{}, err
		}
	}

	status := "updated"
	if preview {
		status = "would-update"
	}

	return MCPSyncResult{Harness: h.Name, Path: h.MCP, Status: status, Detail: note}, nil
}

func syncCodexTOML(
	p paths.Paths,
	servers map[string]MCPServer,
	preview bool,
	backup *state.RunBackup,
) (MCPSyncResult, error) {
	target := p.CodexConfig()
	original := readOptionalUTF8(target)
	base := strings.TrimRight(managedTOMLBlock.ReplaceAllString(original, "\n"), " \t\r\n")

	unmanaged, err := existingCodexServers(base, target)
	if err != nil {
		return MCPSyncResult{}, err
	}

	managedServers := filterManagedServers(servers, unmanaged)
	rendered := composeCodexTOML(base, managedServers)

	if strings.TrimSpace(rendered) != "" {
		if err := config.ValidateTOML(rendered); err != nil {
			return MCPSyncResult{}, fmt.Errorf("validate rendered codex config: %w", err)
		}
	}

	if state.IsFile(target) && original == rendered {
		return MCPSyncResult{
			Harness: "codex",
			Path:    target,
			Status:  "unchanged",
			Detail:  fmt.Sprintf("%d server(s)", len(managedServers)),
		}, nil
	}

	if !preview {
		if err := writeCodexTOML(target, rendered, backup); err != nil {
			return MCPSyncResult{}, err
		}
	}

	status := "updated"
	if preview {
		status = "would-update"
	}

	return MCPSyncResult{
		Harness: "codex",
		Path:    target,
		Status:  status,
		Detail:  codexMCPNote(servers, managedServers),
	}, nil
}

func readOptionalUTF8(target string) string {
	raw, err := os.ReadFile(target)
	if err != nil {
		return ""
	}

	return strings.TrimPrefix(string(raw), "\ufeff")
}

func existingCodexServers(base string, target string) (map[string]bool, error) {
	unmanaged := map[string]bool{}
	if strings.TrimSpace(base) == "" {
		return unmanaged, nil
	}

	var parsed map[string]any
	if _, err := toml.Decode(base, &parsed); err != nil {
		return nil, fmt.Errorf("parse existing codex config %s: %w", target, err)
	}

	if existingServers, ok := parsed["mcp_servers"].(map[string]any); ok {
		for k := range existingServers {
			unmanaged[k] = true
		}
	}

	return unmanaged, nil
}

func filterManagedServers(
	servers map[string]MCPServer,
	unmanaged map[string]bool,
) map[string]MCPServer {
	out := map[string]MCPServer{}

	for name, srv := range servers {
		if !unmanaged[name] {
			out[name] = srv
		}
	}

	return out
}

func composeCodexTOML(base string, managedServers map[string]MCPServer) string {
	block := ""
	if len(managedServers) > 0 {
		block = renderCodexTOMLBlock(managedServers)
	}

	switch {
	case base != "" && block != "":
		return base + "\n\n" + block
	case base != "":
		return base + "\n"
	default:
		return block
	}
}

func writeCodexTOML(target string, rendered string, backup *state.RunBackup) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return err
	}

	if err := backup.Save(target); err != nil {
		return err
	}

	return os.WriteFile(target, []byte(rendered), 0o600)
}

func codexMCPNote(all map[string]MCPServer, managed map[string]MCPServer) string {
	skipped := len(all) - len(managed)
	note := fmt.Sprintf("%d managed", len(managed))

	if skipped > 0 {
		note += fmt.Sprintf(", %d unmanaged kept", skipped)
	}

	badVars := map[string]bool{}

	for _, srv := range managed {
		for _, v := range unsupportedCodexNames(srv) {
			badVars[v] = true
		}
	}

	if len(badVars) > 0 {
		list := sortedKeys(badVars)
		sort.Strings(list)
		note += fmt.Sprintf(", Codex cannot read %s where it is used", strings.Join(list, ", "))
	}

	return note
}

func SyncMCP(p paths.Paths, preview bool) ([]MCPSyncResult, error) {
	if !state.IsFile(p.TetherMCP()) {
		return nil, nil
	}

	servers := LoadCanonicalMCP(p.TetherMCP())
	manifestPath := filepath.Join(p.StateDir, mcpManifestFile)
	managed := loadStringSetMap(manifestPath)
	keep := config.Load(p.TetherConfig()).Sync.BackupKeep
	backup := state.NewRunBackup(p.Home, p.BackupsDir(), "mcp", keep)

	var results []MCPSyncResult

	for _, h := range InstalledHarnesses(p) {
		var (
			res MCPSyncResult
			err error
		)

		if h.MCPFormat == "codex" {
			res, err = syncCodexTOML(p, servers, preview, backup)
		} else {
			res, err = syncJSONTarget(h, servers, managed, preview, backup)
		}

		if err != nil {
			return results, err
		}

		results = append(results, res)
	}

	if !preview {
		if err := saveStringSetMap(manifestPath, managed); err != nil {
			return results, err
		}
	}

	return results, nil
}

func toStringMap(raw any) map[string]string {
	m, ok := raw.(map[string]any)
	if !ok {
		return map[string]string{}
	}

	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = fmt.Sprint(v)
	}

	return out
}
