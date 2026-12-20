package harness

import (
	"github.com/zirachw/tether/internal/workspace"
)

type (
	MCPSyncResult = workspace.MCPSyncResult
)

func SyncMCP(p Paths, preview bool) ([]MCPSyncResult, error) {
	return workspace.SyncMCP(p, preview)
}
