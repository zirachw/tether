package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/zirachw/tether"
	"github.com/zirachw/tether/internal/config"
	"github.com/zirachw/tether/internal/hooks"
	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/system"
)

type cliEnv struct {
	ctx    context.Context
	paths  paths.Paths
	sys    system.Adapter
	cfg    config.TetherConfig
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	prompt system.PromptFunc
	isTTY  func() bool
}

func (e *cliEnv) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(e.stdout, format, args...)
}

func (e *cliEnv) println(args ...any) {
	_, _ = fmt.Fprintln(e.stdout, args...)
}

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(
	ctx context.Context,
	args []string,
	stdin io.Reader,
	stdout io.Writer,
	stderr io.Writer,
) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		printUsage(stdout)

		return 0
	}

	if args[0] == "-v" || args[0] == "--version" || args[0] == "version" {
		_, _ = fmt.Fprintf(stdout, "tether %s\n", tether.Version)

		return 0
	}

	p, err := paths.For("", nil, "")
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)

		return 1
	}

	if args[0] == "hook" {
		return cmdHook(ctx, args[1:], p, stdin, stdout, stderr)
	}

	sys, err := system.Current(p.SystemName)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)

		return 1
	}

	env := &cliEnv{
		ctx:    ctx,
		paths:  p,
		sys:    sys,
		cfg:    config.Load(p.TetherConfig()),
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
		isTTY:  system.IsInteractiveStdin,
	}

	code, err := dispatch(env, args[0], args[1:])
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)

		return 1
	}

	return code
}

func dispatch(env *cliEnv, cmd string, args []string) (int, error) {
	handlers := map[string]func(*cliEnv, []string) (int, error){
		"status":      cmdStatus,
		"init-config": cmdInitConfig,
		"config":      cmdConfig,
		"skills":      cmdSkills,
		"mcp":         cmdMCP,
		"claude":      cmdClaude,
		"t3":          cmdT3,
		"agy":         cmdAgy,
		"sessions":    cmdSessions,
		"sync":        cmdSync,
		"export":      cmdExport,
		"import":      cmdImport,
		"share":       cmdShare,
		"update":      cmdUpdate,
		"check":       cmdCheck,
	}

	fn, ok := handlers[cmd]
	if !ok {
		return 1, fmt.Errorf("unknown command %q; run 'tether --help' for usage", cmd)
	}

	return fn(env, args)
}

func cmdHook(
	ctx context.Context,
	args []string,
	p paths.Paths,
	stdin io.Reader,
	stdout io.Writer,
	stderr io.Writer,
) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: tether hook <command-gate|antigravity> [flags]")

		return 1
	}

	switch args[0] {
	case "command-gate":
		if err := hooks.RunCommandGateHook(ctx, stdin, stdout, p.TetherConfig()); err != nil {
			_, _ = fmt.Fprintln(stderr, err)

			return 1
		}

		return 0
	case "antigravity":
		if len(args) < 2 {
			_, _ = fmt.Fprintln(
				stderr,
				"usage: tether hook antigravity <--pre-command|--post-edit|--stop>",
			)

			return 1
		}

		if err := hooks.RunAntigravityHook(
			ctx, args[1], stdin, stdout, p.TetherConfig(),
		); err != nil {
			_, _ = fmt.Fprintln(stderr, err)

			return 1
		}

		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "unknown hook %q\n", args[0])

		return 1
	}
}

func printUsage(w io.Writer) {
	lines := []string{
		"tether - Sync sessions, skills, rules, MCP, and hooks across coding agents.",
		"",
		"Usage: tether <command> [flags]",
		"",
		"Commands:",
		"  status       Read-only snapshot across every harness",
		"  init-config  Seed ~/.tether/ templates without overwriting existing files",
		"  config       Sync global guidance and safety hooks to installed harnesses",
		"  skills       Sync canonical private/public skills across harnesses",
		"  mcp          Sync canonical MCP servers across harnesses",
		"  claude       Sync Claude Desktop sidebars across accounts",
		"  t3           Sync harness sessions into T3 Code",
		"  agy          Sync Antigravity desktop and T3 ACP profiles",
		"  sessions     Run claude, agy, and t3 session sync together",
		"  sync         Run sessions, skills, mcp, and config sync",
		"  share        Copy chats between Claude, Codex, OpenCode, Antigravity, and T3 Code",
		"  export       Create a portable zip handover bundle",
		"  import       Restore a handover bundle with checksum verification",
		"  update       Update installed harness CLIs",
		"  check        Run deterministic codebase and lesson gates",
		"  hook         Run native hook adapters (command-gate, antigravity)",
	}
	_, _ = fmt.Fprintln(w, strings.Join(lines, "\n"))
}

// Reorder lets flags appear after positional args just like standard GNU CLIs.
func reorderFlags(args []string, valueFlags map[string]bool) []string {
	var flags, positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i:]...)

			break
		}

		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			name := strings.TrimLeft(arg, "-")

			if !strings.Contains(name, "=") && valueFlags[name] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}

			continue
		}

		positional = append(positional, arg)
	}

	return append(flags, positional...)
}
