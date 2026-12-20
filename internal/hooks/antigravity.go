package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/zirachw/tether/internal/config"
	"github.com/zirachw/tether/internal/paths"
)

const externalGateTimeout = 25 * time.Second

func ResolveGateCommand(gate config.ExternalGate, home string) []string {
	script := gate.Script
	if strings.HasPrefix(script, "~/") || strings.HasPrefix(script, `~\`) {
		if userHome, err := os.UserHomeDir(); err == nil {
			script = filepath.Join(userHome, script[2:])
		}
	} else if !filepath.IsAbs(script) {
		script = filepath.Join(home, script)
	}

	info, err := os.Stat(script)
	if err != nil || info.IsDir() {
		return nil
	}

	if strings.EqualFold(filepath.Ext(script), ".py") {
		py := findPython()
		if py == "" {
			return nil
		}

		return append([]string{py, script}, gate.Args...)
	}

	return append([]string{script}, gate.Args...)
}

func findPython() string {
	for _, name := range []string{"python", "python3"} {
		if found, err := exec.LookPath(name); err == nil {
			return found
		}
	}

	return ""
}

func runExternalGate(ctx context.Context, argv []string, payload map[string]any) (int, string) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return 0, ""
	}

	callCtx, cancel := context.WithTimeout(ctx, externalGateTimeout)
	defer cancel()

	cmd := exec.CommandContext(callCtx, argv[0], argv[1:]...)
	cmd.Stdin = bytes.NewReader(encoded)

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	err = cmd.Run()
	if err == nil {
		return 0, strings.TrimSpace(stderr.String())
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), strings.TrimSpace(stderr.String())
	}

	return 1, strings.TrimSpace(stderr.String())
}

func HandlePreCommand(ctx context.Context, event map[string]any, configPath string) map[string]any {
	command := extractArg(event, "CommandLine", "command")
	cwd := stringField(event, "cwd", ".")

	cfg := config.LoadHooks(configPath).CommandGate
	decision, reason := Decide(command, cfg)

	if decision == "allow" && cfg.CheckGitAuthorIdentity {
		if problem := IdentityProblem(ctx, command, cwd); problem != "" {
			decision, reason = "ask", problem
		}
	}

	if decision == "allow" {
		return map[string]any{"decision": "allow"}
	}

	return map[string]any{"decision": decision, "reason": reason}
}

func HandlePostEdit(ctx context.Context, event map[string]any, configPath string) map[string]any {
	gates := config.LoadHooks(configPath)
	if gates.Profile != config.ProfileFull {
		return map[string]any{}
	}

	target := extractArg(event, "Path", "path")
	if target == "" {
		return map[string]any{}
	}

	if info, err := os.Stat(target); err != nil || info.IsDir() {
		return map[string]any{}
	}

	payload := map[string]any{
		"tool_input": map[string]any{"file_path": target},
		"cwd":        stringField(event, "cwd", "."),
		"session_id": stringField(event, "conversationId", "default"),
	}
	home := gateHome(configPath)

	var failures []string

	for _, gate := range gates.PostEditGates {
		argv := ResolveGateCommand(gate, home)
		if len(argv) == 0 {
			continue
		}

		if code, msg := runExternalGate(ctx, argv, payload); code == 2 && msg != "" {
			failures = append(failures, msg)
		}
	}

	if len(failures) == 0 {
		return map[string]any{}
	}

	return map[string]any{
		"overwriteResult": "File saved, but convention gates failed. Fix these issues:\n\n" +
			strings.Join(failures, "\n\n"),
	}
}

func HandleStop(ctx context.Context, event map[string]any, configPath string) map[string]any {
	if active, ok := event["continuationActive"].(bool); ok && active {
		return map[string]any{}
	}

	gates := config.LoadHooks(configPath)
	if gates.Profile != config.ProfileFull {
		return map[string]any{}
	}

	payload := map[string]any{
		"session_id":       stringField(event, "conversationId", "default"),
		"stop_hook_active": false,
		"cwd":              stringField(event, "cwd", "."),
	}
	home := gateHome(configPath)

	var reasons []string

	for _, gate := range gates.StopGates {
		argv := ResolveGateCommand(gate, home)
		if len(argv) == 0 {
			continue
		}

		if code, msg := runExternalGate(ctx, argv, payload); code == 2 && msg != "" {
			reasons = append(reasons, msg)
		}
	}

	if len(reasons) == 0 {
		return map[string]any{}
	}

	return map[string]any{"decision": "continue", "reason": strings.Join(reasons, "\n\n")}
}

func RunAntigravityHook(
	ctx context.Context,
	flag string,
	stdin io.Reader,
	stdout io.Writer,
	configPath string,
) error {
	var event map[string]any
	if err := json.NewDecoder(stdin).Decode(&event); err != nil {
		return fmt.Errorf("decode antigravity hook event: %w", err)
	}

	var result map[string]any

	switch flag {
	case "--pre-command":
		result = HandlePreCommand(ctx, event, configPath)
	case "--post-edit":
		result = HandlePostEdit(ctx, event, configPath)
	case "--stop":
		result = HandleStop(ctx, event, configPath)
	default:
		return fmt.Errorf("unknown antigravity hook flag %q", flag)
	}

	return json.NewEncoder(stdout).Encode(result)
}

func gateHome(configPath string) string {
	if configPath != "" {
		return filepath.Dir(configPath)
	}

	return paths.DefaultTetherHome()
}

func extractArg(event map[string]any, keys ...string) string {
	toolCall, ok := event["toolCall"].(map[string]any)
	if !ok {
		return ""
	}

	args, ok := toolCall["args"].(map[string]any)
	if !ok {
		return ""
	}

	for _, key := range keys {
		if val, ok := args[key].(string); ok && val != "" {
			return val
		}
	}

	return ""
}

func stringField(event map[string]any, key string, fallback string) string {
	if val, ok := event[key].(string); ok && val != "" {
		return val
	}

	return fallback
}
