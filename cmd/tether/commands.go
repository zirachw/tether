package main

import (
	"flag"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zirachw/tether/internal/aggregators/t3code"
	"github.com/zirachw/tether/internal/checks"
	"github.com/zirachw/tether/internal/config"
	"github.com/zirachw/tether/internal/harnesses"
	"github.com/zirachw/tether/internal/sessions"
	"github.com/zirachw/tether/internal/state"
	"github.com/zirachw/tether/internal/status"
	"github.com/zirachw/tether/internal/system"
	"github.com/zirachw/tether/internal/workspace"
)

func cmdStatus(env *cliEnv, _ []string) (int, error) {
	env.println(status.Render(env.ctx, env.paths, env.sys))

	return 0, nil
}

func cmdInitConfig(env *cliEnv, args []string) (int, error) {
	fs := flag.NewFlagSet("init-config", flag.ContinueOnError)
	fs.SetOutput(env.stderr)
	preview := fs.Bool("preview", false, "show files to create without writing")

	if err := fs.Parse(reorderFlags(args, nil)); err != nil {
		return 1, err
	}

	created, err := workspace.InitTetherHome(env.paths, *preview)
	if err != nil {
		return 1, err
	}

	verb := "created"
	if *preview {
		verb = "to create"
	}

	env.printf("init-config: %d file(s) %s\n", len(created), verb)

	for _, item := range created {
		env.printf("  %s\n", item)
	}

	return 0, nil
}

func cmdConfig(env *cliEnv, args []string) (int, error) {
	fs := flag.NewFlagSet("config", flag.ContinueOnError)
	fs.SetOutput(env.stderr)
	preview := fs.Bool("preview", false, "preview changes")
	hooksFlag := fs.String("hooks", "", "hook profile")

	if err := fs.Parse(reorderFlags(args, map[string]bool{"hooks": true})); err != nil {
		return 1, err
	}

	profile := env.cfg.Hooks.Profile

	if *hooksFlag != "" {
		if !config.IsValidHookProfile(*hooksFlag) {
			return 1, fmt.Errorf("invalid hook profile %q", *hooksFlag)
		}

		profile = *hooksFlag
	}

	changed, warnings, err := workspace.SyncConfigs(env.paths, profile, *preview)
	if err != nil {
		return 1, err
	}

	for _, msg := range warnings {
		env.printf("warning: %s\n", msg)
	}

	verb := "updated"
	if *preview {
		verb = "to update"
	}

	env.printf("config: %d file(s) %s\n", len(changed), verb)

	for _, item := range changed {
		env.printf("  %s\n", item)
	}

	printMissingHarnesses(env)

	return 0, nil
}

func printMissingHarnesses(env *cliEnv) {
	installed := map[string]bool{}
	for _, h := range workspace.InstalledHarnesses(env.paths) {
		installed[h.Name] = true
	}

	var missing []string

	for _, h := range workspace.AllHarnesses(env.paths) {
		if !installed[h.Name] {
			missing = append(missing, h.Label)
		}
	}

	if len(missing) > 0 {
		env.printf("config: skipped, not installed: %s\n", strings.Join(missing, ", "))
	}
}

func cmdSkills(env *cliEnv, args []string) (int, error) {
	fs := flag.NewFlagSet("skills", flag.ContinueOnError)
	fs.SetOutput(env.stderr)
	preview := fs.Bool("preview", false, "preview changes")
	pull := fs.Bool("pull", false, "pull harness-only skills into canonical")

	if err := fs.Parse(reorderFlags(args, nil)); err != nil {
		return 1, err
	}

	results, err := workspace.SyncSkills(env.paths, *preview, *pull)
	if err != nil {
		return 1, err
	}

	if len(results) == 0 {
		env.println("skills: already in sync")

		return 0, nil
	}

	for _, item := range results {
		env.printf(
			"skills: %-10s %s (%s) %s\n",
			item.Status, item.Name, item.Harness, item.Detail,
		)
	}

	return 0, nil
}

func cmdMCP(env *cliEnv, args []string) (int, error) {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(env.stderr)
	preview := fs.Bool("preview", false, "preview changes")

	if err := fs.Parse(reorderFlags(args, nil)); err != nil {
		return 1, err
	}

	results, err := workspace.SyncMCP(env.paths, *preview)
	if err != nil {
		return 1, err
	}

	if len(results) == 0 {
		env.printf("mcp: %s not found (run init-config first)\n", env.paths.TetherMCP())

		return 0, nil
	}

	for _, item := range results {
		env.printf(
			"mcp: %-12s %-11s %s (%s)\n",
			item.Status, item.Harness, item.Path, item.Detail,
		)
	}

	return 0, nil
}

func cmdClaude(env *cliEnv, args []string) (int, error) {
	fs := flag.NewFlagSet("claude", flag.ContinueOnError)
	fs.SetOutput(env.stderr)
	preview := fs.Bool("preview", false, "preview changes")
	includeCLI := fs.Bool("include-cli", env.cfg.Sync.ClaudeDesktopIncludeCLI, "include CLI chats")
	days := fs.Int("days", env.cfg.Sync.ClaudeDesktopDays, "days of history")

	if err := fs.Parse(reorderFlags(args, map[string]bool{"days": true})); err != nil {
		return 1, err
	}

	actions, err := harnesses.SyncClaudeDesktop(
		env.ctx, env.paths, env.sys, *preview, *includeCLI, *days, nil, env.prompt,
	)
	if err != nil {
		return 1, err
	}

	printClaudeActions(env, actions, *preview)

	return 0, nil
}

func cmdT3(env *cliEnv, args []string) (int, error) {
	fs := flag.NewFlagSet("t3", flag.ContinueOnError)
	fs.SetOutput(env.stderr)
	preview := fs.Bool("preview", false, "preview changes")
	choose := fs.Bool("choose", false, "choose actions interactively")
	exactCWD := fs.Bool("exact-cwd", false, "require exact cwd match")

	if err := fs.Parse(reorderFlags(args, nil)); err != nil {
		return 1, err
	}

	matchSub := env.cfg.Sync.T3MatchSubfolders
	if *exactCWD {
		matchSub = false
	}

	var approved map[string]bool

	if *choose && !*preview {
		planned, err := sessions.SyncT3Code(
			env.ctx, env.paths, env.sys, env.cfg, true, nil, &matchSub, nil, env.prompt,
		)
		if err != nil {
			return 1, err
		}

		approved = promptChoose(env, reviewItemsFrom(nil, planned, nil))
		if len(approved) == 0 {
			return 0, nil
		}
	}

	actions, err := sessions.SyncT3Code(
		env.ctx, env.paths, env.sys, env.cfg, *preview, nil, &matchSub, approved, env.prompt,
	)
	if err != nil {
		return 1, err
	}

	printT3Actions(env, actions, *preview)

	return 0, nil
}

func cmdAgy(env *cliEnv, args []string) (int, error) {
	fs := flag.NewFlagSet("agy", flag.ContinueOnError)
	fs.SetOutput(env.stderr)
	preview := fs.Bool("preview", false, "preview changes")
	choose := fs.Bool("choose", false, "choose actions interactively")

	if err := fs.Parse(reorderFlags(args, nil)); err != nil {
		return 1, err
	}

	var approved map[string]bool

	if *choose && !*preview {
		planned, err := harnesses.SyncAntigravity(env.ctx, env.paths, env.sys, true, nil)
		if err != nil {
			return 1, err
		}

		approved = promptChoose(env, reviewItemsFrom(planned, nil, nil))
		if len(approved) == 0 {
			return 0, nil
		}
	}

	actions, err := harnesses.SyncAntigravity(env.ctx, env.paths, env.sys, *preview, approved)
	if err != nil {
		return 1, err
	}

	printAgyActions(env, actions, *preview)

	return 0, nil
}

func cmdSessions(env *cliEnv, args []string) (int, error) {
	fs := flag.NewFlagSet("sessions", flag.ContinueOnError)
	fs.SetOutput(env.stderr)
	preview := fs.Bool("preview", false, "preview changes")
	choose := fs.Bool("choose", false, "choose actions interactively")
	includeCLI := fs.Bool("include-cli", env.cfg.Sync.ClaudeDesktopIncludeCLI, "include CLI chats")

	if err := fs.Parse(reorderFlags(args, nil)); err != nil {
		return 1, err
	}

	var approved map[string]bool

	if *choose && !*preview {
		picked, err := chooseAllSessions(env, *includeCLI)
		if err != nil || len(picked) == 0 {
			return 0, err
		}

		approved = picked
	}

	return runAllSessions(env, *preview, *includeCLI, approved)
}

func chooseAllSessions(env *cliEnv, includeCLI bool) (map[string]bool, error) {
	days := env.cfg.Sync.ClaudeDesktopDays

	pClaude, err := harnesses.SyncClaudeDesktop(
		env.ctx, env.paths, env.sys, true, includeCLI, days, nil, env.prompt,
	)
	if err != nil {
		return nil, err
	}

	pAgy, err := harnesses.SyncAntigravity(env.ctx, env.paths, env.sys, true, nil)
	if err != nil {
		return nil, err
	}

	pT3, err := sessions.SyncT3Code(
		env.ctx, env.paths, env.sys, env.cfg, true, nil, nil, nil, env.prompt,
	)
	if err != nil {
		return nil, err
	}

	return promptChoose(env, reviewItemsFrom(pAgy, pT3, pClaude)), nil
}

func runAllSessions(
	env *cliEnv,
	preview bool,
	includeCLI bool,
	approved map[string]bool,
) (int, error) {
	days := env.cfg.Sync.ClaudeDesktopDays

	cActions, err := harnesses.SyncClaudeDesktop(
		env.ctx, env.paths, env.sys, preview, includeCLI, days, approved, env.prompt,
	)
	if err != nil {
		return 1, err
	}

	printClaudeActions(env, cActions, preview)

	aActions, err := harnesses.SyncAntigravity(env.ctx, env.paths, env.sys, preview, approved)
	if err != nil {
		return 1, err
	}

	printAgyActions(env, aActions, preview)

	tActions, err := sessions.SyncT3Code(
		env.ctx, env.paths, env.sys, env.cfg, preview, nil, nil, approved, env.prompt,
	)
	if err != nil {
		return 1, err
	}

	printT3Actions(env, tActions, preview)

	return 0, nil
}

func cmdSync(env *cliEnv, args []string) (int, error) {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(env.stderr)
	preview := fs.Bool("preview", false, "preview changes")
	hooksFlag := fs.String("hooks", "", "hook profile")
	includeCLI := fs.Bool("include-cli", env.cfg.Sync.ClaudeDesktopIncludeCLI, "include CLI chats")

	if err := fs.Parse(reorderFlags(args, map[string]bool{"hooks": true})); err != nil {
		return 1, err
	}

	if _, err := runAllSessions(env, *preview, *includeCLI, nil); err != nil {
		return 1, err
	}

	skillRes, err := workspace.SyncSkills(env.paths, *preview, false)
	if err != nil {
		return 1, err
	}

	for _, item := range skillRes {
		env.printf(
			"skills: %-10s %s (%s) %s\n",
			item.Status, item.Name, item.Harness, item.Detail,
		)
	}

	mcpRes, err := workspace.SyncMCP(env.paths, *preview)
	if err != nil {
		return 1, err
	}

	for _, item := range mcpRes {
		env.printf(
			"mcp: %-12s %-11s %s (%s)\n",
			item.Status, item.Harness, item.Path, item.Detail,
		)
	}

	var cfgArgs []string
	if *preview {
		cfgArgs = append(cfgArgs, "--preview")
	}

	if *hooksFlag != "" {
		cfgArgs = append(cfgArgs, "--hooks", *hooksFlag)
	}

	return cmdConfig(env, cfgArgs)
}

func cmdExport(env *cliEnv, args []string) (int, error) {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	fs.SetOutput(env.stderr)
	outDir := fs.String("out", "", "output directory")
	includeMachine := fs.Bool("include-machine", false, "include machine.md")
	includeSessions := fs.Bool("include-sessions", false, "include session state")

	if err := fs.Parse(reorderFlags(args, map[string]bool{"out": true})); err != nil {
		return 1, err
	}

	archive, err := workspace.ExportBundle(env.paths, *outDir, *includeMachine, *includeSessions)
	if err != nil {
		return 1, err
	}

	env.printf("exported: %s\n", archive)

	return 0, nil
}

func cmdImport(env *cliEnv, args []string) (int, error) {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	fs.SetOutput(env.stderr)
	preview := fs.Bool("preview", false, "preview import")
	force := fs.Bool("force", false, "overwrite conflicts")
	includeMachine := fs.Bool("include-machine", false, "include machine.md")
	includeSessions := fs.Bool("include-sessions", false, "include session state")

	if err := fs.Parse(reorderFlags(args, nil)); err != nil {
		return 1, err
	}

	if fs.NArg() < 1 {
		return 1, fmt.Errorf("usage: tether import <bundle.zip> [flags]")
	}

	actions, err := workspace.ImportBundle(
		fs.Arg(0), env.paths, *preview, *force, *includeMachine, *includeSessions,
	)
	if err != nil {
		return 1, err
	}

	applied, conflicts := 0, 0

	for _, item := range actions {
		env.printf("import: %-15s %s -> %s\n", item.Status, item.ArchivePath, item.Dest)

		switch item.Status {
		case "create", "update":
			applied++
		case "conflict":
			conflicts++
		}
	}

	verb := "applied"
	if *preview {
		verb = "planned"
	}

	env.printf(
		"import: %d %s, %d conflict(s), %d total\n",
		applied, verb, conflicts, len(actions),
	)

	return 0, nil
}

func cmdUpdate(env *cliEnv, args []string) (int, error) {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(env.stderr)
	preview := fs.Bool("preview", false, "preview updates")

	if err := fs.Parse(reorderFlags(args, nil)); err != nil {
		return 1, err
	}

	known := workspace.KnownToolNames()

	var unknown []string

	for _, name := range fs.Args() {
		if !slices.Contains(known, name) {
			unknown = append(unknown, name)
		}
	}

	if len(unknown) > 0 {
		return 1, fmt.Errorf(
			"unknown harness %s. Choose from %s",
			strings.Join(unknown, ", "), strings.Join(known, ", "),
		)
	}

	results := workspace.UpdateHarnesses(env.ctx, fs.Args(), *preview, nil, nil)
	failed := false

	for _, item := range results {
		loc := item.Path
		if loc == "" {
			loc = "not on PATH"
		}

		env.printf("update: %-8s %-9s %s\n", item.Status, item.Name, loc)

		if len(item.Command) > 0 {
			env.printf("  %s\n", strings.Join(item.Command, " "))
		}

		if item.Status == "failed" {
			failed = true
		}
	}

	env.println("update: desktop apps update themselves or through their store")

	if failed {
		return 1, nil
	}

	return 0, nil
}

func cmdCheck(env *cliEnv, args []string) (int, error) {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(env.stderr)
	onlyFlag := fs.String("only", "", "comma-separated rule filter")
	listFlag := fs.Bool("list", false, "list check rules")
	lessonsFlag := fs.Bool("lessons", false, "audit lessons coverage")

	if err := fs.Parse(reorderFlags(args, map[string]bool{"only": true})); err != nil {
		return 1, err
	}

	if *listFlag {
		for _, spec := range checks.Describe(env.cfg.Checks) {
			st := "off"
			if spec.Enabled {
				st = "on "
			}

			env.printf("%-16s [%s] %s\n", spec.Rule, st, spec.Description)
		}

		return 0, nil
	}

	if *lessonsFlag {
		return printLessonAudits(env)
	}

	targets := fs.Args()
	if len(targets) == 0 {
		targets = []string{"."}
	}

	var only map[string]bool
	if *onlyFlag != "" {
		only = map[string]bool{}

		for _, part := range strings.Split(*onlyFlag, ",") {
			if name := strings.TrimSpace(part); name != "" {
				only[name] = true
			}
		}
	}

	findings := checks.Run(targets, env.cfg.Checks, only)
	for _, item := range findings {
		env.printf("%s:%d: %s: %s\n", item.Path, item.Line, item.Rule, item.Message)
	}

	if len(findings) > 0 {
		env.printf("check: %d finding(s)\n", len(findings))

		return 1, nil
	}

	env.println("check: ok (0 findings)")

	return 0, nil
}

func printLessonAudits(env *cliEnv) (int, error) {
	folder := env.paths.TetherLessons()

	audits, err := checks.AuditLessons(folder, env.cfg.Checks)
	if err != nil {
		return 1, err
	}

	if old := folder + ".md"; state.IsFile(old) {
		env.printf("lessons: `tether config` moves %s, which is no longer read\n", old)
	}

	if len(audits) == 0 {
		env.printf("lessons: no cards such as `## L01 Title` in %s\n", folder)

		return 0, nil
	}

	covered := 0

	for _, item := range audits {
		st := "manual"
		names := item.Manual

		if item.Covered() {
			st = "auto  "
			names = item.Automated
			covered++
		}

		label := strings.Join(names, ", ")
		if label == "" {
			label = "-"
		}

		env.printf("%s [%s] %s (%s)\n", item.Entry.LessonID, st, item.Entry.Title, label)
	}

	env.printf("lessons: %d of %d backed by an automated check\n", covered, len(audits))

	return 0, nil
}

func promptChoose(env *cliEnv, items []sessions.ReviewItem) map[string]bool {
	inputFn := env.prompt
	if inputFn == nil {
		inputFn = system.DefaultPrompt
	}

	outFn := func(line string) { env.println(line) }

	return sessions.ChooseItems(items, inputFn, outFn)
}

func reviewItemsFrom(
	agy []harnesses.AntigravitySyncAction,
	t3 []t3code.Action,
	claude []harnesses.ClaudeSyncAction,
) []sessions.ReviewItem {
	var items []sessions.ReviewItem

	for _, item := range claude {
		items = append(items, sessions.ReviewItem{
			Key:      item.Key(),
			Kind:     item.Kind,
			Harness:  "claude-desktop",
			Label:    fmt.Sprintf("%s %s", item.SessionID, item.Title),
			Conflict: item.Conflict,
		})
	}

	for _, item := range agy {
		items = append(items, sessions.ReviewItem{
			Key:     item.Key(),
			Kind:    item.Kind,
			Harness: "antigravity",
			Label: fmt.Sprintf(
				"%s (%d steps -> %s) %s",
				item.ConversationID, item.StepCount, filepath.Base(item.TargetRoot), item.Title,
			),
			Conflict: item.Conflict,
		})
	}

	for _, item := range t3 {
		items = append(items, sessions.ReviewItem{
			Key:     item.Key(),
			Kind:    item.Kind,
			Harness: "t3:" + item.Driver,
			Label: fmt.Sprintf(
				"%s (+%d msgs) %s", item.ThreadID, item.AddedMessages, item.Title,
			),
			Conflict: item.Conflict,
		})
	}

	return items
}

func printT3Actions(env *cliEnv, actions []t3code.Action, preview bool) {
	if len(actions) == 0 {
		env.println("t3: already up to date")

		return
	}

	verb := actionVerb(preview)
	for _, item := range actions {
		env.printf(
			"t3: %s %s%s [%s] %s (+%d msgs) %s\n",
			verb, item.Kind, conflictTag(item.Conflict), item.Driver,
			item.ThreadID, item.AddedMessages, item.Title,
		)
	}
}

func printAgyActions(env *cliEnv, actions []harnesses.AntigravitySyncAction, preview bool) {
	if len(actions) == 0 {
		env.println("agy: already up to date")

		return
	}

	verb := actionVerb(preview)
	for _, item := range actions {
		env.printf(
			"agy: %s %s%s %s (%d steps) -> %s\n",
			verb, item.Kind, conflictTag(item.Conflict), item.ConversationID,
			item.StepCount, filepath.Base(item.TargetRoot),
		)
	}
}

func printClaudeActions(env *cliEnv, actions []harnesses.ClaudeSyncAction, preview bool) {
	if len(actions) == 0 {
		env.println("claude-desktop: already up to date")

		return
	}

	verb := actionVerb(preview)
	for _, item := range actions {
		env.printf(
			"claude-desktop: %s %s%s %s %s\n",
			verb, item.Kind, conflictTag(item.Conflict), item.SessionID, item.Title,
		)
	}
}

func actionVerb(preview bool) string {
	if preview {
		return "would"
	}

	return "applied"
}

func conflictTag(conflict bool) string {
	if conflict {
		return " [conflict]"
	}

	return ""
}
