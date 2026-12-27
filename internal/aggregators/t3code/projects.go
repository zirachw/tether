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

// MissingProjects maps the folder of a chat to the project that T3 Code needs for it.
func MissingProjects(
	ctx context.Context,
	p paths.Paths,
	folders []string,
	matchSubfolders bool,
) (map[string]string, error) {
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

	missing := map[string]string{}

	for _, folder := range folders {
		if _, _, ok := matchProject(folder, projects, p.SystemName, matchSubfolders); ok {
			continue
		}

		if canBeProject(folder) {
			missing[folder] = folder
		} else if parent := remainingParent(folder, p.Home); matchSubfolders && parent != "" {
			missing[folder] = parent
		}
	}

	return missing, nil
}

// A lost folder leaves its chats to the nearest parent, but a folder like Documents is too wide.
func remainingParent(folder string, home string) string {
	parent := paths.NearestFolder(folder, home)
	rel, err := filepath.Rel(home, parent)

	if parent == "" || err != nil || !strings.ContainsRune(rel, filepath.Separator) ||
		!canBeProject(parent) {
		return ""
	}

	return parent
}

// The t3 command is a batch file on Windows, so a name with shell characters is not passed to it.
func canBeProject(folder string) bool {
	if strings.ContainsAny(folder, shellSpecials) {
		return false
	}

	info, err := os.Stat(filepath.Clean(folder))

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

	for i, folder := range folders {
		system.Progress(ctx, "T3 Code: new project %d of %d, %s", i+1, len(folders), folder)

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
