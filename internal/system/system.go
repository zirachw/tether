package system

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type Adapter interface {
	PIDAlive(ctx context.Context, pid int) bool
	MatchingPIDs(ctx context.Context, names []string) []int
	ClosePIDs(ctx context.Context, pids []int, force bool)
	T3ProcessNames() []string
	ClaudeProcessNames() []string
	AntigravityProcessNames() []string
	IsLink(path string) bool
	RemoveLink(path string) error
}

type PromptFunc func(prompt string) string

const (
	CloseTimeout = 15 * time.Second
	ForceTimeout = 10 * time.Second
)

func T3PIDs(ctx context.Context, sys Adapter, userdataDir string) []int {
	var pids []int

	runtimeFile := filepath.Join(userdataDir, "server-runtime.json")
	if raw, err := os.ReadFile(runtimeFile); err == nil {
		var payload struct {
			PID int `json:"pid"`
		}

		err := json.Unmarshal(raw, &payload)
		if err == nil && payload.PID > 0 && sys.PIDAlive(ctx, payload.PID) {
			pids = append(pids, payload.PID)
		}
	}

	for _, pid := range sys.MatchingPIDs(ctx, sys.T3ProcessNames()) {
		if !slices.Contains(pids, pid) {
			pids = append(pids, pid)
		}
	}

	return pids
}

func IsT3Running(ctx context.Context, sys Adapter, userdataDir string) bool {
	return len(T3PIDs(ctx, sys, userdataDir)) > 0
}

func IsClaudeDesktopRunning(ctx context.Context, sys Adapter) bool {
	return len(sys.MatchingPIDs(ctx, sys.ClaudeProcessNames())) > 0
}

func IsAntigravityRunning(ctx context.Context, sys Adapter) bool {
	return len(sys.MatchingPIDs(ctx, sys.AntigravityProcessNames())) > 0
}

func IsInteractiveStdin() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}

	return (info.Mode() & os.ModeCharDevice) != 0
}

func DefaultPrompt(prompt string) string {
	_, _ = fmt.Fprint(os.Stdout, prompt)

	reader := bufio.NewReader(os.Stdin)
	line, _ := reader.ReadString('\n')

	return strings.TrimSpace(line)
}

func EnsureClosed(
	ctx context.Context,
	sys Adapter,
	appName string,
	findPIDs func() []int,
	prompt PromptFunc,
) error {
	pids := findPIDs()
	if len(pids) == 0 {
		return nil
	}

	if prompt == nil {
		if !IsInteractiveStdin() {
			return fmt.Errorf("%s is running. Close %s first or use --preview", appName, appName)
		}

		prompt = DefaultPrompt
	}

	answer := strings.ToLower(strings.TrimSpace(
		prompt(fmt.Sprintf("%s is running. Close it now to continue? [y/N] ", appName)),
	))
	if answer != "y" && answer != "yes" {
		return fmt.Errorf("cancelled because %s is still running. Nothing was changed", appName)
	}

	sys.ClosePIDs(ctx, pids, false)

	if !waitUntil(func() bool { return len(findPIDs()) == 0 }, CloseTimeout) {
		if remaining := findPIDs(); len(remaining) > 0 {
			sys.ClosePIDs(ctx, remaining, true)
		}

		if !waitUntil(func() bool { return len(findPIDs()) == 0 }, ForceTimeout) {
			return fmt.Errorf("%s did not exit. Nothing was changed", appName)
		}
	}

	return nil
}

func waitUntil(cond func() bool, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for !cond() && time.Now().Before(deadline) {
		time.Sleep(250 * time.Millisecond)
	}

	return cond()
}

func runCapture(ctx context.Context, name string, args ...string) string {
	callCtx, cancel := context.WithTimeout(ctx, CloseTimeout)
	defer cancel()

	out, err := exec.CommandContext(callCtx, name, args...).Output()
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(out))
}

func removeLinkDefault(target string) error {
	info, err := os.Lstat(target)
	if err != nil {
		return err
	}

	if info.Mode()&os.ModeSymlink != 0 {
		return os.Remove(target)
	}

	return os.Remove(target)
}
