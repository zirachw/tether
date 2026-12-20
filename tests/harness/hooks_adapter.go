package harness

import (
	"context"

	"github.com/zirachw/tether/internal/hooks"
)

func HandleAgyPreCommand(ctx context.Context, ev map[string]any, cfgPath string) map[string]any {
	return hooks.HandlePreCommand(ctx, ev, cfgPath)
}
