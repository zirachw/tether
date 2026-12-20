package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zirachw/tether/internal/config"
	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/sqlite"
	"github.com/zirachw/tether/internal/state"
)

type (
	Paths        = paths.Paths
	TetherConfig = config.TetherConfig
	RunBackup    = state.RunBackup
)

type FakeSystem struct {
	ClaudePIDs []int
	T3PIDs     []int
	AgyPIDs    []int
	Links      map[string]bool
	Closed     []int
}

type Env struct {
	T     *testing.T
	Root  string
	Paths Paths
	Sys   *FakeSystem
	Cfg   TetherConfig
}

func NewEnv(t *testing.T) *Env {
	t.Helper()

	root := t.TempDir()
	home := filepath.Join(root, "home")
	p := Paths{
		SystemName:        "Linux",
		Home:              home,
		TetherHome:        filepath.Join(home, ".tether"),
		StateDir:          filepath.Join(root, "state"),
		ClaudeHome:        filepath.Join(home, ".claude"),
		ClaudeDesktopData: filepath.Join(root, "claude-desktop"),
		ClaudeGatewayData: filepath.Join(root, "claude-gateway"),
		CodexHome:         filepath.Join(home, ".codex"),
		GeminiHome:        filepath.Join(home, ".gemini"),
		T3Userdata:        filepath.Join(home, ".t3", "userdata"),
		OpenCodeConfigDir: filepath.Join(home, ".config", "opencode"),
		OpenCodeDataDir:   filepath.Join(home, ".local", "share", "opencode"),
	}

	return &Env{
		T:     t,
		Root:  root,
		Paths: p,
		Sys:   &FakeSystem{Links: map[string]bool{}},
		Cfg:   config.Default(),
	}
}

func (f *FakeSystem) PIDAlive(_ context.Context, pid int) bool {
	for _, list := range [][]int{f.ClaudePIDs, f.T3PIDs, f.AgyPIDs} {
		for _, id := range list {
			if id == pid {
				return true
			}
		}
	}

	return false
}

func (f *FakeSystem) MatchingPIDs(_ context.Context, names []string) []int {
	for _, name := range names {
		lower := strings.ToLower(name)
		switch {
		case strings.Contains(lower, "claude"):
			return append([]int{}, f.ClaudePIDs...)
		case strings.Contains(lower, "t3"):
			return append([]int{}, f.T3PIDs...)
		case strings.Contains(lower, "antigravity") || strings.Contains(lower, "agy"):
			return append([]int{}, f.AgyPIDs...)
		}
	}

	return nil
}

func (f *FakeSystem) ClosePIDs(_ context.Context, pids []int, _ bool) {
	f.Closed = append(f.Closed, pids...)
	f.ClaudePIDs = nil
	f.T3PIDs = nil
	f.AgyPIDs = nil
}

func (f *FakeSystem) T3ProcessNames() []string { return []string{"t3-code"} }

func (f *FakeSystem) ClaudeProcessNames() []string { return []string{"claude"} }

func (f *FakeSystem) AntigravityProcessNames() []string { return []string{"antigravity"} }

func (f *FakeSystem) IsLink(path string) bool { return f.Links[path] }

func (f *FakeSystem) RemoveLink(path string) error {
	delete(f.Links, path)

	return os.RemoveAll(path)
}

func Dedent(lines ...string) string {
	return strings.Join(lines, "\n") + "\n"
}

func WriteFile(t *testing.T, target string, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", target, err)
	}

	if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", target, err)
	}
}

func FileExists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

func PathsFor(systemName string, env map[string]string, home string) (Paths, error) {
	return paths.For(systemName, env, home)
}

func NormalizeFSPath(raw string, systemName string) string {
	return paths.NormalizeFSPath(raw, systemName)
}

func DefaultConfig() TetherConfig { return config.Default() }

func LoadConfig(path string) TetherConfig { return config.Load(path) }

func NewRunBackup(home string, dir string, prefix string, keep int) *RunBackup {
	return state.NewRunBackup(home, dir, prefix, keep)
}

func OpenSQLiteRW(path string) (any, error) { return sqlite.OpenRW(path) }

func BackupSQLiteTo(ctx context.Context, src string, dst string) error {
	return sqlite.BackupTo(ctx, src, dst)
}

func ExecSQL(t *testing.T, dbPath string, query string, args ...any) {
	t.Helper()

	db, err := sqlite.OpenRW(dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}

	defer func() { _ = db.Close() }()

	if _, err := db.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatalf("exec sql: %v", err)
	}
}

func QueryIntSQL(t *testing.T, dbPath string, query string, args ...any) int {
	t.Helper()

	db, err := sqlite.OpenRO(dbPath)
	if err != nil {
		t.Fatalf("open sqlite ro: %v", err)
	}

	defer func() { _ = db.Close() }()

	var n int
	if err := db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("query int: %v", err)
	}

	return n
}
