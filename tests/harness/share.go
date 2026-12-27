package harness

import (
	"context"

	"github.com/zirachw/tether/internal/harnesses"
	"github.com/zirachw/tether/internal/sessions"
	"github.com/zirachw/tether/internal/system"
)

type (
	NormalizedChat = harnesses.NormalizedSession
	SharePlan      = sessions.SharePlan
)

func GatherSessions(
	ctx context.Context,
	p Paths,
	cfg TetherConfig,
	providers []string,
) []NormalizedChat {
	return sessions.Gather(ctx, p, cfg, providers, nil)
}

func SelectSessions(
	p Paths,
	all []NormalizedChat,
	sources []string,
	days *int,
) []NormalizedChat {
	return sessions.SelectSessions(p, all, sources, days)
}

func PlanShare(
	p Paths,
	all []NormalizedChat,
	chosen []NormalizedChat,
	targets []string,
) []SharePlan {
	return sessions.PlanShare(p, all, chosen, targets)
}

func ShareChats(
	ctx context.Context,
	p Paths,
	sys system.Adapter,
	cfg TetherConfig,
	plans []SharePlan,
	find sessions.CommandFinder,
) ([]SharePlan, error) {
	return sessions.ShareChats(ctx, p, sys, cfg, plans, find, nil)
}

func WithProgress(ctx context.Context, report func(string)) context.Context {
	return system.WithProgress(ctx, report)
}

func ShareToT3(
	ctx context.Context,
	p Paths,
	sys system.Adapter,
	cfg TetherConfig,
	chosen []NormalizedChat,
	preview bool,
	find sessions.CommandFinder,
) ([]SharePlan, error) {
	return sessions.ShareToT3(ctx, p, sys, cfg, chosen, preview, find, nil)
}
