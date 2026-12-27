package t3code

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/sqlite"
	"github.com/zirachw/tether/internal/system"
)

const (
	projectAddTimeout = time.Minute
	shellSpecials     = "&|<>^%!\""
)

func FoldersWithoutProject(
	ctx context.Context,
	p paths.Paths,
	folders []string,
	matchSubfolders bool,
) ([]string, error) {
	if _, err := os.Stat(p.T3DB()); err != nil {
		return nil, nil
	}

	db, err := sqlite.OpenRO(p.T3DB())
	if err != nil {
		return nil, err
	}

	defer func() { _ = db.Close() }()

	projects, err := loadProjects(ctx, db, p.SystemName)
	if err != nil {
		return nil, err
	}

	var missing []string

	seen := map[string]bool{}

	for _, folder := range folders {
		norm := paths.NormalizeFSPath(folder, p.SystemName)
		if seen[norm] || !canBeProject(folder) {
			continue
		}

		seen[norm] = true

		if _, _, ok := matchProject(folder, projects, p.SystemName, matchSubfolders); !ok {
			missing = append(missing, folder)
		}
	}

	return missing, nil
}

// A whole drive is no project, and the t3 command is a batch file on Windows.
func canBeProject(folder string) bool {
	clean := filepath.Clean(folder)
	if filepath.Dir(clean) == clean || strings.ContainsAny(folder, shellSpecials) {
		return false
	}

	info, err := os.Stat(clean)

	return err == nil && info.IsDir()
}

func AddProjects(
	ctx context.Context,
	p paths.Paths,
	sys system.Adapter,
	folders []string,
	command []string,
	prompt system.PromptFunc,
) (map[string]string, error) {
	refused := map[string]string{}
	if len(folders) == 0 {
		return refused, nil
	}

	findPIDs := func() []int { return system.T3PIDs(ctx, sys, p.T3Userdata) }
	if err := system.EnsureClosed(ctx, sys, "T3 Code", findPIDs, prompt); err != nil {
		return nil, err
	}

	for _, folder := range folders {
		if err := addProject(ctx, p, folder, command); err != nil {
			refused[folder] = err.Error()
		}
	}

	return refused, nil
}

func addProject(ctx context.Context, p paths.Paths, folder string, command []string) error {
	callCtx, cancel := context.WithTimeout(ctx, projectAddTimeout)
	defer cancel()

	args := append(append([]string{}, command[1:]...), "project", "add", folder)
	cmd := exec.CommandContext(callCtx, command[0], args...)

	cmd.Env = append(os.Environ(), "T3CODE_HOME="+filepath.Dir(p.T3Userdata))

	if out, err := cmd.CombinedOutput(); err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")

		return fmt.Errorf("T3 Code did not add a project: %w: %s", err, lines[len(lines)-1])
	}

	return nil
}
