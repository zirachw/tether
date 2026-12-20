package harness

import (
	"github.com/zirachw/tether/internal/workspace"
)

func InitTetherHome(p Paths, preview bool) ([]string, error) {
	return workspace.InitTetherHome(p, preview)
}

func SyncConfigs(p Paths, profile string, preview bool) ([]string, []string, error) {
	return workspace.SyncConfigs(p, profile, preview)
}
