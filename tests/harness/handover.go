package harness

import (
	"github.com/zirachw/tether/internal/workspace"
)

type (
	ImportAction = workspace.ImportAction
)

func ExportBundle(p Paths, outDir string, machine bool, sess bool) (string, error) {
	return workspace.ExportBundle(p, outDir, machine, sess)
}

func ImportBundle(
	bundle string,
	p Paths,
	preview bool,
	force bool,
	machine bool,
	sess bool,
) ([]ImportAction, error) {
	return workspace.ImportBundle(bundle, p, preview, force, machine, sess)
}
