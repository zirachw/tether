package harness

import (
	"github.com/zirachw/tether/internal/config"
	"github.com/zirachw/tether/internal/hooks"
)

type (
	CommandGateCfg = config.CommandGateConfig
)

func DefaultCommandGate() CommandGateCfg { return config.DefaultHooks().CommandGate }

func DecideCommand(cmd string, cfg CommandGateCfg) (string, string) {
	return hooks.Decide(cmd, cfg)
}
