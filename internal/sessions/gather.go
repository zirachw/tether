package sessions

import (
	"context"
	"slices"

	"github.com/zirachw/tether/internal/aggregators/t3code"
	"github.com/zirachw/tether/internal/config"
	"github.com/zirachw/tether/internal/harnesses"
	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/system"
)

var AllProviders = []string{"claude", "codex", "antigravity", "opencode"}

func Gather(
	ctx context.Context,
	p paths.Paths,
	cfg config.TetherConfig,
	providers []string,
	seenClaude map[string][]string,
) []harnesses.NormalizedSession {
	if len(providers) == 0 {
		providers = AllProviders
	}

	var out []harnesses.NormalizedSession

	if slices.Contains(providers, "claude") {
		system.Progress(ctx, "Reading the chats in Claude")

		out = append(out, gatherClaude(p, cfg, seenClaude)...)
	}

	if slices.Contains(providers, "codex") {
		system.Progress(ctx, "Reading the chats in Codex")

		out = append(out, harnesses.LoadCodexSessions(
			ctx, p.CodexSessions(), p.CodexStateDB(), cfg.Models,
		)...)
	}

	if slices.Contains(providers, "antigravity") {
		system.Progress(ctx, "Reading the chats in Antigravity")

		roots := append([]string{p.AntigravityData()}, p.AntigravityExtraRoots...)
		roots = append(roots, p.T3AntigravityACPDirs()...)
		out = append(out, harnesses.LoadAntigravitySessions(ctx, roots, cfg.Models)...)
	}

	if slices.Contains(providers, "opencode") {
		system.Progress(ctx, "Reading the chats in OpenCode")

		out = append(out, harnesses.LoadOpenCodeSessions(ctx, p.OpenCodeDB(), true)...)
	}

	return out
}

func gatherClaude(
	p paths.Paths,
	cfg config.TetherConfig,
	seenClaude map[string][]string,
) []harnesses.NormalizedSession {
	chats := harnesses.CollectClaudeChats(p)
	owned := map[string]bool{}

	for _, chat := range chats {
		for _, cid := range chat.IDs {
			owned[cid] = true
		}
	}

	deleted := harnesses.CollectDeletedClaudeIDs(p)
	for nativeID, older := range seenClaude {
		if !deleted[nativeID] {
			continue
		}

		for _, cid := range older {
			if !owned[cid] {
				deleted[cid] = true
			}
		}
	}

	loaded := harnesses.LoadClaudeSessions(
		p.ClaudeProjects(),
		deleted,
		cfg.Models,
		harnesses.CollectArchivedClaudeIDs(p),
		chats,
		p.StateDir,
	)
	folders := harnesses.CollectClaudeFolders(p)

	// The history keeps the folder where a chat started, and only the app knows where it was moved
	for i := range loaded {
		if folder := folders[loaded[i].NativeID]; folder != "" {
			loaded[i].CWD = folder
		}
	}

	return loaded
}

func SyncT3Code(
	ctx context.Context,
	p paths.Paths,
	sys system.Adapter,
	cfg config.TetherConfig,
	preview bool,
	providers []string,
	matchSubfolders *bool,
	approvedKeys map[string]bool,
	prompt system.PromptFunc,
) ([]t3code.Action, error) {
	useSub := cfg.Sync.T3MatchSubfolders
	if matchSubfolders != nil {
		useSub = *matchSubfolders
	}

	return syncT3(ctx, p, sys, cfg, t3code.SyncOptions{
		Preview:         preview,
		MatchSubfolders: useSub,
		ApprovedKeys:    approvedKeys,
		Prompt:          prompt,
	}, providers)
}

func syncT3(
	ctx context.Context,
	p paths.Paths,
	sys system.Adapter,
	cfg config.TetherConfig,
	opts t3code.SyncOptions,
	providers []string,
) ([]t3code.Action, error) {
	if opts.WithArchived {
		opts.MatchSubfolders = cfg.Sync.T3MatchSubfolders
	}

	opts.BackupKeep = cfg.Sync.BackupKeep

	seenClaude := t3code.LoadSeen(p.StateDir)["claudeAgent"]
	linked := LinkCopies(p, Gather(ctx, p, cfg, providers, seenClaude))

	return t3code.SyncWithBackup(ctx, p, sys, linked, opts)
}
