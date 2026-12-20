package workspace

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type HarnessTool struct {
	Name      string
	Packages  []string
	OwnUpdate string
}

type UpdateResult struct {
	Name    string
	Status  string
	Path    string
	Command []string
}

const updateTimeout = 15 * time.Minute

var Tools = []HarnessTool{
	{Name: "claude", Packages: []string{"@anthropic-ai/claude-code"}, OwnUpdate: "update"},
	{Name: "codex", Packages: []string{"@openai/codex"}, OwnUpdate: "update"},
	{Name: "agy", OwnUpdate: "update"},
	{Name: "opencode", Packages: []string{"@opencode/cli", "opencode-ai"}, OwnUpdate: "upgrade"},
}

func KnownToolNames() []string {
	names := make([]string, len(Tools))
	for i, t := range Tools {
		names[i] = t.Name
	}

	return names
}

func findNPMInstall(executable string, packages []string) (string, string, bool) {
	parent := filepath.Dir(executable)

	resolved, err := filepath.EvalSymlinks(executable)
	if err != nil {
		resolved = executable
	}

	for _, pkg := range packages {
		pkgPath := filepath.FromSlash(pkg)

		candidate := filepath.Join(parent, "node_modules", pkgPath)
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return parent, pkg, true
		}

		suffix := "/node_modules/" + pkg
		curr := filepath.Dir(resolved)

		for curr != "" && curr != filepath.Dir(curr) {
			if strings.HasSuffix(filepath.ToSlash(curr), suffix) {
				parts := len(strings.Split(pkg, "/"))
				modules := curr

				for i := 0; i < parts; i++ {
					modules = filepath.Dir(modules)
				}

				prefix := filepath.Dir(modules)
				if filepath.Base(prefix) == "lib" {
					prefix = filepath.Dir(prefix)
				}

				return prefix, pkg, true
			}

			curr = filepath.Dir(curr)
		}
	}

	return "", "", false
}

func UpdateCommand(tool HarnessTool, executable string, find func(string) string) []string {
	if prefix, pkg, ok := findNPMInstall(executable, tool.Packages); ok {
		npm := find("npm")
		if npm == "" {
			return nil
		}

		return []string{npm, "install", "-g", "--prefix", prefix, pkg + "@latest"}
	}

	if tool.OwnUpdate != "" {
		return []string{executable, tool.OwnUpdate}
	}

	return nil
}

func DefaultLookPath(name string) string {
	found, err := exec.LookPath(name)
	if err != nil {
		return ""
	}

	return found
}

func DefaultRunUpdate(ctx context.Context, command []string) int {
	callCtx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()

	cmd := exec.CommandContext(callCtx, command[0], command[1:]...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "update: %v\n", err)

		return 1
	}

	return 0
}

func UpdateHarnesses(
	ctx context.Context,
	names []string,
	preview bool,
	find func(string) string,
	run func(context.Context, []string) int,
) []UpdateResult {
	if find == nil {
		find = DefaultLookPath
	}

	if run == nil {
		run = DefaultRunUpdate
	}

	var results []UpdateResult

	for _, tool := range Tools {
		if len(names) > 0 && !slices.Contains(names, tool.Name) {
			continue
		}

		found := find(tool.Name)
		if found == "" {
			results = append(results, UpdateResult{Name: tool.Name, Status: "missing"})

			continue
		}

		command := UpdateCommand(tool, found, find)
		if len(command) == 0 {
			results = append(results, UpdateResult{Name: tool.Name, Status: "manual", Path: found})

			continue
		}

		status := "planned"

		if !preview {
			if run(ctx, command) == 0 {
				status = "updated"
			} else {
				status = "failed"
			}
		}

		results = append(results, UpdateResult{
			Name:    tool.Name,
			Status:  status,
			Path:    found,
			Command: command,
		})
	}

	return results
}
