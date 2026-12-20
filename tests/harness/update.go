package harness

import (
	"context"

	"github.com/zirachw/tether/internal/workspace"
)

type (
	UpdateResult = workspace.UpdateResult
)

func UpdateHarnesses(
	ctx context.Context,
	names []string,
	preview bool,
	find func(string) string,
	run func(context.Context, []string) int,
) []UpdateResult {
	return workspace.UpdateHarnesses(ctx, names, preview, find, run)
}
