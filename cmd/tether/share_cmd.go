package main

import (
	"flag"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/zirachw/tether/internal/harnesses"
	"github.com/zirachw/tether/internal/sessions"
	"github.com/zirachw/tether/internal/system"
)

func cmdShare(env *cliEnv, args []string) (int, error) {
	fs := flag.NewFlagSet("share", flag.ContinueOnError)
	fs.SetOutput(env.stderr)
	fromFlag := fs.String("from", "", "comma-separated source apps")
	toFlag := fs.String("to", "", "comma-separated target apps or all")
	daysFlag := fs.Int("days", -1, "only share sessions updated in last N days")
	preview := fs.Bool("preview", false, "preview share actions")

	valFlags := map[string]bool{"from": true, "to": true, "days": true}
	if err := fs.Parse(reorderFlags(args, valFlags)); err != nil {
		return 1, err
	}

	sources, targets, err := parseShareFlags(*fromFlag, *toFlag)
	if err != nil {
		return 1, err
	}

	var daysPtr *int

	if *daysFlag >= 0 {
		d := *daysFlag
		daysPtr = &d
	}

	picks := len(sources) == 0 && daysPtr == nil
	if (picks || len(targets) == 0) && env.prompt == nil && !env.isTTY() {
		return 1, fmt.Errorf("share: pass --from or --days, and --to, outside an interactive shell")
	}

	env.ctx = system.WithProgress(env.ctx, timedProgress(env))
	gathered := sessions.Gather(env.ctx, env.paths, env.cfg, nil, nil)
	chosen := sessions.SelectSessions(env.paths, gathered, sources, daysPtr)

	if picks && len(chosen) > 0 {
		chosen, err = pickShareChats(env, chosen)
		if err != nil {
			return 1, err
		}
	}

	if len(chosen) == 0 {
		env.println("share: no chat to share")

		return 0, nil
	}

	if len(targets) == 0 {
		targets, err = pickShareTargets(env)
		if err != nil {
			return 1, err
		}
	}

	return executeSharePlans(env, gathered, chosen, targets, *preview)
}

func parseShareFlags(fromFlag string, toFlag string) ([]string, []string, error) {
	var (
		sources, targets []string
		err              error
	)

	if fromFlag != "" {
		sources, err = parseAppNames(
			fromFlag, []string{"claude", "codex", "antigravity", "opencode"},
		)
		if err != nil {
			return nil, nil, err
		}
	}

	if toFlag != "" {
		targets, err = parseAppNames(toFlag, sessions.ShareTargetsAll)
		if err != nil {
			return nil, nil, err
		}
	}

	return sources, targets, nil
}

func parseAppNames(raw string, known []string) ([]string, error) {
	var names []string

	seen := map[string]bool{}

	for _, part := range strings.Split(raw, ",") {
		name := strings.ToLower(strings.TrimSpace(part))
		if name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}

	if len(names) == 1 && names[0] == "all" {
		return slices.Clone(known), nil
	}

	var unknown []string

	for _, name := range names {
		if !slices.Contains(known, name) {
			unknown = append(unknown, name)
		}
	}

	if len(unknown) > 0 || len(names) == 0 {
		return nil, fmt.Errorf(
			"unknown app %q. Choose from %s",
			strings.Join(unknown, ", "), strings.Join(known, ", "),
		)
	}

	return names, nil
}

func pickNumbers(env *cliEnv, prompt string, total int) ([]int, error) {
	in := env.prompt
	if in == nil {
		in = system.DefaultPrompt
	}

	picked, ok := sessions.ParseSelection(in(prompt), total)
	if !ok {
		return nil, fmt.Errorf("share: invalid selection, nothing was shared")
	}

	out := make([]int, 0, len(picked))
	for n := range picked {
		out = append(out, n-1)
	}

	sort.Ints(out)

	return out, nil
}

func pickShareChats(
	env *cliEnv,
	chosen []harnesses.NormalizedSession,
) ([]harnesses.NormalizedSession, error) {
	for idx, item := range chosen {
		note := ""
		if item.Archived {
			note = " (archived)"
		}

		env.printf(
			"  %3d. %-11s %s%s\n",
			idx+1, sessions.AppLabels[item.Driver], item.Title, note,
		)
	}

	nums, err := pickNumbers(env, "Chats to share, such as 1,3-5 or all: ", len(chosen))
	if err != nil {
		return nil, err
	}

	filtered := make([]harnesses.NormalizedSession, 0, len(nums))
	for _, idx := range nums {
		filtered = append(filtered, chosen[idx])
	}

	return filtered, nil
}

func pickShareTargets(env *cliEnv) ([]string, error) {
	parts := make([]string, len(sessions.ShareTargetsAll))
	for i, name := range sessions.ShareTargetsAll {
		parts[i] = fmt.Sprintf("%d. %s", i+1, name)
	}

	env.printf("  %s\n", strings.Join(parts, "  "))

	nums, err := pickNumbers(env, "Apps to share them to: ", len(sessions.ShareTargetsAll))
	if err != nil {
		return nil, err
	}

	targets := make([]string, 0, len(nums))
	for _, idx := range nums {
		targets = append(targets, sessions.ShareTargetsAll[idx])
	}

	return targets, nil
}

func executeSharePlans(
	env *cliEnv,
	gathered []harnesses.NormalizedSession,
	chosen []harnesses.NormalizedSession,
	targets []string,
	preview bool,
) (int, error) {
	var apps []string

	wantT3 := false

	for _, name := range targets {
		if name == "t3" {
			wantT3 = true
		} else {
			apps = append(apps, name)
		}
	}

	plans := sessions.PlanShare(env.paths, gathered, chosen, apps)
	reportSharePlan(env, plans, len(chosen))

	if !preview {
		var err error

		plans, err = sessions.ShareChats(
			env.ctx, env.paths, env.sys, env.cfg, plans, nil, env.prompt,
		)
		if err != nil {
			return 1, err
		}
	}

	if wantT3 {
		system.Progress(env.ctx, "T3 Code: comparing its chats, which reads all apps again")

		t3Plans, err := sessions.ShareToT3(
			env.ctx, env.paths, env.sys, env.cfg, chosen, preview, nil, env.prompt,
		)
		if err != nil {
			return 1, err
		}

		plans = append(plans, t3Plans...)
	}

	return printSharePlans(env, plans, preview), nil
}

func timedProgress(env *cliEnv) func(string) {
	started := time.Now()

	return func(text string) {
		passed := int(time.Since(started).Seconds())
		env.printf("[%d:%02d] %s\n", passed/60, passed%60, text)
	}
}

func reportSharePlan(env *cliEnv, plans []sessions.SharePlan, chats int) {
	open := map[string]int{}
	same := 0

	for _, plan := range plans {
		if plan.Status == "copy" || plan.Status == "update" {
			open[plan.Target]++
		} else {
			same++
		}
	}

	parts := []string{fmt.Sprintf("%d chats found", chats)}

	for _, name := range sessions.ShareTargetOrder {
		if open[name] > 0 {
			parts = append(parts, fmt.Sprintf("%d for %s", open[name], name))
		}
	}

	if same > 0 {
		parts = append(parts, fmt.Sprintf("%d already up to date", same))
	}

	system.Progress(env.ctx, "%s", strings.Join(parts, ", "))
}

func printSharePlans(env *cliEnv, plans []sessions.SharePlan, preview bool) int {
	failed := false
	counts := map[string]int{}

	for _, plan := range plans {
		counts[plan.Status]++
		origin := sessions.AppLabels[plan.Session.Driver]
		env.printf(
			"share: %-7s %s -> %-9s %s\n",
			plan.Status, origin, plan.Target, plan.Session.Title,
		)
		env.printf("  %s\n", plan.Detail)

		if plan.Status == "failed" {
			failed = true
		}
	}

	env.printf(
		"share: %d copied, %d updated, %d already up to date, %d failed\n",
		counts["copy"], counts["update"], counts["skip"], counts["failed"],
	)

	if preview {
		env.println("share: preview only, nothing was written")
	}

	if failed {
		return 1
	}

	return 0
}
