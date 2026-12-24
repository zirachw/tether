package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/zirachw/tether/internal/config"
)

type CommandRule struct {
	Pattern *regexp.Regexp
	Reason  string
}

const (
	cmdStart   = `(?:^|[\s;&|(` + "`" + `'"])`
	gitTimeout = 10 * time.Second
	maxSubject = 72
)

var (
	CommitTypes = []string{
		"feat", "fix", "ci", "docs", "test", "refactor",
		"chore", "perf", "build", "style", "revert",
	}

	commitSubjectRe = regexp.MustCompile(
		`^(?:` + strings.Join(CommitTypes, "|") + `)(?:\([\w./-]+\))?!?: [a-z0-9` + "`" + `]`,
	)
	aiAttributionRe = regexp.MustCompile(
		`(?i)co-authored-by:.*(?:claude|anthropic|codex|openai|gemini)|generated with \[?claude`,
	)
	gitCommitRe      = regexp.MustCompile(cmdStart + `git\s+commit\b`)
	gitCommitPushRe  = regexp.MustCompile(cmdStart + `git\s+(?:-C\s+\S+\s+)?(?:commit|push)\b`)
	gitDirFlagRe     = regexp.MustCompile(`git\s+-C\s+("[^"]+"|'[^']+'|\S+)`)
	cdDirRe          = regexp.MustCompile(`(?:^|[;&|]\s*)cd\s+("[^"]+"|'[^']+'|[^\s;&|]+)`)
	commitMsgFlagRe  = regexp.MustCompile(`^[^\n]*?\s-m\s+("(?:[^"\\]|\\.)*"|'[^']*')`)
	commitHeredocRe  = regexp.MustCompile(`^[^\n]*?<<-?\s*'?(\w+)'?[^\n]*\n`)
	fileHeredocCmd   = regexp.MustCompile(`^\s*(?:cat|tee)\b`)
	fileHeredocDelim = regexp.MustCompile(`<<-?\s*'?(\w+)'?`)

	noVerifyRules = []CommandRule{
		{
			// The flag may stand far from git, such as after a long message or in a variable.
			Pattern: regexp.MustCompile(
				`(?s)\bgit\b.*--no-verify\b|--no-verify\b.*\bgit\b`,
			),
			Reason: "Never skip hooks with --no-verify. Fix what the hook reports.",
		},
	}

	pushAndPRRules = []CommandRule{
		{
			Pattern: regexp.MustCompile(cmdStart + `git\s+push\b`),
			Reason:  "Pushing needs the user's approval.",
		},
		{
			Pattern: regexp.MustCompile(
				cmdStart + `(?:gh|glab)\s+(?:pr|mr)\s+` +
					`(?:create|merge|close|approve|comment|note)\b`,
			),
			Reason: "Changing a pull or merge request needs the user's approval.",
		},
		{
			Pattern: regexp.MustCompile(cmdStart + `(?:gh|glab)\s+release\s+create\b`),
			Reason:  "Publishing a release needs the user's approval.",
		},
	}

	broadStageRules = []CommandRule{
		{
			Pattern: regexp.MustCompile(
				cmdStart + `git\s+add\s+(?:[^;&|]*\s)?(?:-A|--all|\.|-u|--update)(?:\s|$|[;&|])`,
			),
			Reason: "Stage paths by name so no agent file or private doc is committed.",
		},
		{
			Pattern: regexp.MustCompile(
				cmdStart + `git\s+commit(?:\s+-[^\s"']+)*\s+-(?:a|am|-all)(?:\s|$)`,
			),
			Reason: "Stage paths by name instead of `git commit -a`" +
				" so no private doc is committed.",
		},
	}

	installRules = []CommandRule{
		{
			Pattern: regexp.MustCompile(
				cmdStart + `(?:python\s+-m\s+pip|pip3?|uv\s+pip)\s+install\b`,
			),
			Reason: "Installing packages needs the user's approval.",
		},
		{
			Pattern: regexp.MustCompile(
				cmdStart + `(?:uv\s+(?:add|tool\s+install)|go\s+install|cargo\s+install)\b`,
			),
			Reason: "Adding a dependency or tool needs the user's approval.",
		},
		{
			Pattern: regexp.MustCompile(
				cmdStart + `(?:npm|pnpm|yarn|bun)\s+(?:install|i|add)\s+(?:-g\b|[^-\s&|;])`,
			),
			Reason: "Adding a dependency needs the user's approval.",
		},
		{
			Pattern: regexp.MustCompile(
				cmdStart + `(?:winget|choco|scoop|apt|apt-get|brew)\s+install\b`,
			),
			Reason: "Installing software needs the user's approval.",
		},
	}
)

func StripFileHeredocs(command string) string {
	lines := strings.Split(command, "\n")

	var kept []string

	var delimiter string

	for _, line := range lines {
		if delimiter != "" {
			if strings.TrimSpace(line) == delimiter {
				delimiter = ""
			}

			continue
		}

		if delim := fileHeredocDelimiter(line); delim != "" {
			kept = append(kept, line)
			delimiter = delim

			continue
		}

		kept = append(kept, line)
	}

	return strings.Join(kept, "\n")
}

func fileHeredocDelimiter(line string) string {
	if !fileHeredocCmd.MatchString(line) {
		return ""
	}

	if !strings.Contains(line, ">") && !strings.Contains(line, "tee") {
		return ""
	}

	if match := fileHeredocDelim.FindStringSubmatch(line); match != nil {
		return match[1]
	}

	return ""
}

func CommitSubject(command string) string {
	loc := gitCommitRe.FindStringIndex(command)
	if loc == nil {
		return ""
	}

	rest := command[loc[1]:]

	if match := commitHeredocRe.FindStringSubmatchIndex(rest); match != nil {
		delim := rest[match[2]:match[3]]
		body := rest[match[1]:]

		for _, line := range strings.Split(body, "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == delim {
				break
			}

			if trimmed != "" {
				return trimmed
			}
		}

		return ""
	}

	if match := commitMsgFlagRe.FindStringSubmatch(rest); match != nil {
		quoted := match[1]
		inner := quoted[1 : len(quoted)-1]

		if strings.TrimSpace(inner) == "" {
			return ""
		}

		return strings.TrimSpace(strings.Split(inner, "\n")[0])
	}

	return ""
}

func commitProblem(command string, cfg config.CommandGateConfig) string {
	if !gitCommitRe.MatchString(command) {
		return ""
	}

	if cfg.DenyAIAttribution && aiAttributionRe.MatchString(command) {
		return "Commits never carry AI attribution or co-author lines. Remove them."
	}

	if !cfg.CheckCommitSubject {
		return ""
	}

	subject := CommitSubject(command)
	if subject == "" {
		return ""
	}

	if !commitSubjectRe.MatchString(subject) {
		return fmt.Sprintf(
			"Commit subject must be `type: imperative summary` in lowercase, with type one of %s.",
			strings.Join(CommitTypes, ", "),
		)
	}

	if len(subject) > maxSubject || strings.HasSuffix(subject, ".") {
		return "Commit subject must stay under 72 characters with no trailing period."
	}

	return ""
}

func RepoDir(command string, cwd string) string {
	var raw string

	if match := gitDirFlagRe.FindStringSubmatch(command); match != nil {
		raw = match[1]
	} else if match := cdDirRe.FindStringSubmatch(command); match != nil {
		raw = match[1]
	}

	if raw == "" {
		return cwd
	}

	cleaned := strings.Trim(raw, `"'`)
	if filepath.IsAbs(cleaned) {
		return cleaned
	}

	return filepath.Join(cwd, cleaned)
}

func gitOutput(ctx context.Context, dir string, args ...string) string {
	callCtx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()

	cmdArgs := append([]string{"-C", dir}, args...)

	out, err := exec.CommandContext(callCtx, "git", cmdArgs...).Output()
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(out))
}

func IdentityProblem(ctx context.Context, command string, cwd string) string {
	if !gitCommitPushRe.MatchString(command) {
		return ""
	}

	dir := RepoDir(command, cwd)
	email := gitOutput(ctx, dir, "config", "user.email")

	if email == "" {
		return ""
	}

	rawAuthors := gitOutput(ctx, dir, "log", "-200", "--format=%ae")
	if rawAuthors == "" {
		return ""
	}

	for _, line := range strings.Split(rawAuthors, "\n") {
		if strings.TrimSpace(line) == email {
			return ""
		}
	}

	return fmt.Sprintf(
		"Git identity %s has no earlier commit in this repo. Confirm authorship before continuing.",
		email,
	)
}

func compileExtra(rules []config.CustomRule) []CommandRule {
	compiled := make([]CommandRule, 0, len(rules))

	for _, r := range rules {
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			continue
		}

		compiled = append(compiled, CommandRule{Pattern: re, Reason: r.Reason})
	}

	return compiled
}

func Decide(command string, cfg config.CommandGateConfig) (string, string) {
	cleaned := StripFileHeredocs(command)

	var deny []CommandRule
	if cfg.DenyNoVerify {
		deny = append(deny, noVerifyRules...)
	}

	deny = append(deny, compileExtra(cfg.ExtraDeny)...)

	for _, rule := range deny {
		if rule.Pattern.MatchString(cleaned) {
			return "deny", rule.Reason
		}
	}

	if problem := commitProblem(cleaned, cfg); problem != "" {
		return "deny", problem
	}

	var ask []CommandRule
	if cfg.AskOnPushAndPR {
		ask = append(ask, pushAndPRRules...)
	}

	if cfg.AskOnBroadGitAdd {
		ask = append(ask, broadStageRules...)
	}

	if cfg.AskOnPackageInstall {
		ask = append(ask, installRules...)
	}

	ask = append(ask, compileExtra(cfg.ExtraAsk)...)

	for _, rule := range ask {
		if rule.Pattern.MatchString(cleaned) {
			return "ask", rule.Reason
		}
	}

	return "allow", ""
}

func RunCommandGateHook(
	ctx context.Context,
	stdin io.Reader,
	stdout io.Writer,
	configPath string,
) error {
	var event struct {
		CWD       string `json:"cwd"`
		ToolInput struct {
			Command string `json:"command"`
		} `json:"tool_input"`
	}

	if err := json.NewDecoder(stdin).Decode(&event); err != nil {
		return fmt.Errorf("decode hook event: %w", err)
	}

	cfg := config.LoadHooks(configPath).CommandGate
	decision, reason := Decide(event.ToolInput.Command, cfg)

	if decision == "allow" && cfg.CheckGitAuthorIdentity {
		cwd := event.CWD
		if cwd == "" {
			cwd = "."
		}

		if problem := IdentityProblem(ctx, event.ToolInput.Command, cwd); problem != "" {
			decision, reason = "ask", problem
		}
	}

	if decision != "allow" {
		payload := map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":            "PreToolUse",
				"permissionDecision":       decision,
				"permissionDecisionReason": reason,
			},
		}

		return json.NewEncoder(stdout).Encode(payload)
	}

	return nil
}
