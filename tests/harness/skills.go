package harness

import (
	"github.com/zirachw/tether/internal/workspace"
)

type (
	SkillState = workspace.SkillState
)

func SyncSkills(p Paths, preview bool, pull bool) ([]SkillState, error) {
	return workspace.SyncSkills(p, preview, pull)
}
