package harness

import (
	"context"

	"github.com/zirachw/tether/internal/status"
	"github.com/zirachw/tether/internal/system"
)

func RenderStatus(ctx context.Context, p Paths, sys system.Adapter) string {
	return status.Render(ctx, p, sys)
}
