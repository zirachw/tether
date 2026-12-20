package harness

import (
	"github.com/zirachw/tether/internal/checks"
	"github.com/zirachw/tether/internal/config"
)

type (
	ChecksConfig = config.ChecksConfig
	Finding      = checks.Finding
)

func DefaultChecks() ChecksConfig { return config.DefaultChecks() }

func RunChecks(targets []string, cfg ChecksConfig, only map[string]bool) []Finding {
	return checks.Run(targets, cfg, only)
}
