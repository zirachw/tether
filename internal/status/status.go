package status

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/zirachw/tether/internal/harnesses"
	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/sqlite"
	"github.com/zirachw/tether/internal/state"
	"github.com/zirachw/tether/internal/system"
	"github.com/zirachw/tether/internal/workspace"
)

func CountClaudeTranscripts(projectsDir string) int {
	matches, err := filepath.Glob(filepath.Join(projectsDir, "*", "*.jsonl"))
	if err != nil {
		return 0
	}

	return len(matches)
}

func CountCodexThreads(ctx context.Context, stateDB string, sessionsDir string) int {
	if state.IsFile(stateDB) {
		db, err := sqlite.OpenRO(stateDB)
		if err == nil {
			defer func() { _ = db.Close() }()

			var count int

			row := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM threads")
			if err := row.Scan(&count); err == nil {
				return count
			}
		}

		return 0
	}

	if !state.IsDir(sessionsDir) {
		return 0
	}

	count := 0
	_ = filepath.WalkDir(sessionsDir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".jsonl") {
			count++
		}

		return nil
	})

	return count
}

func CountT3State(ctx context.Context, dbPath string) (int, int) {
	if !state.IsFile(dbPath) {
		return 0, 0
	}

	db, err := sqlite.OpenRO(dbPath)
	if err != nil {
		return 0, 0
	}

	defer func() { _ = db.Close() }()

	var projects, threads int
	if err := db.QueryRowContext(
		ctx,
		"SELECT COUNT(*) FROM projection_projects WHERE deleted_at IS NULL",
	).Scan(&projects); err != nil {
		return 0, 0
	}

	if err := db.QueryRowContext(
		ctx,
		"SELECT COUNT(*) FROM orchestration_v2_projection_threads WHERE deleted_at IS NULL",
	).Scan(&threads); err != nil {
		return 0, 0
	}

	return projects, threads
}

func CountOpenCodeSessions(ctx context.Context, dbPath string) int {
	if !state.IsFile(dbPath) {
		return 0
	}

	db, err := sqlite.OpenRO(dbPath)
	if err != nil {
		return 0
	}

	defer func() { _ = db.Close() }()

	var count int
	if err := db.QueryRowContext(
		ctx,
		"SELECT COUNT(*) FROM session_v2 WHERE time_archived IS NULL",
	).Scan(&count); err != nil {
		return 0
	}

	return count
}

func Render(ctx context.Context, p paths.Paths, sys system.Adapter) string {
	claudeSource := harnesses.DefaultClaudeSource(p, sys)
	t3Projects, t3Threads := CountT3State(ctx, p.T3DB())
	agyDesktop := len(harnesses.ReadAntigravitySummaries(ctx, p.AntigravityData()))
	acpDirs := p.T3AntigravityACPDirs()
	agyACP := 0

	for _, dir := range acpDirs {
		agyACP += len(harnesses.ReadAntigravitySummaries(ctx, dir))
	}

	skillStates, _ := workspace.InspectSkills(p)
	drifted := 0

	for _, s := range skillStates {
		if s.Status != "synced" && s.Status != "harness-only" {
			drifted++
		}
	}

	mcpCount := len(workspace.LoadCanonicalMCP(p.TetherMCP()))
	opencodeState := "missing"

	if state.IsDir(p.OpenCodeConfigDir) || state.IsFile(p.OpenCodeDB()) {
		opencodeState = "present"
	}

	lines := []string{
		fmt.Sprintf("OS: %s", p.SystemName),
		fmt.Sprintf("Tether home: %s (%s)", p.TetherHome, presentLabel(state.IsDir(p.TetherHome))),
		fmt.Sprintf("Claude CLI transcripts: %d", CountClaudeTranscripts(p.ClaudeProjects())),
		fmt.Sprintf(
			"Claude Desktop: %s (hub=%s)",
			runningLabel(system.IsClaudeDesktopRunning(ctx, sys)),
			foundLabel(claudeSource != ""),
		),
		fmt.Sprintf(
			"Codex threads: %d", CountCodexThreads(ctx, p.CodexStateDB(), p.CodexSessions()),
		),
		fmt.Sprintf(
			"Antigravity: %s (desktop=%d, t3-acp=%d across %d profile(s))",
			runningLabel(system.IsAntigravityRunning(ctx, sys)),
			agyDesktop, agyACP, len(acpDirs),
		),
		fmt.Sprintf(
			"T3 Code: %s (projects=%d, threads=%d)",
			runningLabel(system.IsT3Running(ctx, sys, p.T3Userdata)),
			t3Projects, t3Threads,
		),
		fmt.Sprintf(
			"OpenCode: %s (sessions=%d)",
			opencodeState, CountOpenCodeSessions(ctx, p.OpenCodeDB()),
		),
		fmt.Sprintf("MCP servers: %d configured", mcpCount),
		fmt.Sprintf("Skills: %d checked, %d needing sync", len(skillStates), drifted),
	}

	return strings.Join(lines, "\n")
}

func presentLabel(ok bool) string {
	if ok {
		return "present"
	}

	return "missing"
}

func foundLabel(ok bool) string {
	if ok {
		return "found"
	}

	return "missing"
}

func runningLabel(ok bool) string {
	if ok {
		return "running"
	}

	return "stopped"
}
