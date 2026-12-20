package sessions_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestClaudeDesktopCopiesAcrossAccounts(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	accA := filepath.Join(p.ClaudeSessions(), "acct-a", "org-a")
	accB := filepath.Join(p.ClaudeSessions(), "acct-b", "org-b")

	if err := os.MkdirAll(accB, 0o750); err != nil {
		t.Fatalf("mkdir accB: %v", err)
	}

	entry, _ := json.Marshal(map[string]any{
		"sessionId":      "local_11111111-1111-4111-8111-111111111111",
		"cliSessionId":   "11111111-1111-4111-8111-111111111111",
		"title":          "Shared Sidebar Chat",
		"lastActivityAt": 1797600000000,
	})
	fileName := "local_11111111-1111-4111-8111-111111111111.json"
	harness.WriteFile(t, filepath.Join(accA, fileName), string(entry))

	actions, err := harness.SyncClaudeDesktop(
		context.Background(), p, env.Sys, false, false, 30, nil,
	)
	if err != nil {
		t.Fatalf("SyncClaudeDesktop: %v", err)
	}

	if len(actions) != 1 || actions[0].Kind != "copy" {
		t.Fatalf("expected 1 copy action, got %+v", actions)
	}

	if !harness.FileExists(filepath.Join(accB, fileName)) {
		t.Fatalf("expected sidebar file copied to account B")
	}
}

func TestClaudeDesktopRevivesNewerDeletedChat(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	accA := filepath.Join(p.ClaudeSessions(), "acct-a", "org-a")
	accB := filepath.Join(p.ClaudeSessions(), "acct-b", "org-b")
	fileName := "local_22222222-2222-4222-8222-222222222222.json"

	v1, _ := json.Marshal(map[string]any{
		"sessionId":      "local_22222222-2222-4222-8222-222222222222",
		"cliSessionId":   "22222222-2222-4222-8222-222222222222",
		"title":          "Continued Chat",
		"lastActivityAt": 1000,
	})
	harness.WriteFile(t, filepath.Join(accA, fileName), string(v1))
	harness.WriteFile(t, filepath.Join(accB, fileName), string(v1))

	if _, err := harness.SyncClaudeDesktop(
		context.Background(), p, env.Sys, false, false, 30, nil,
	); err != nil {
		t.Fatalf("initial sync: %v", err)
	}

	_ = os.Remove(filepath.Join(accB, fileName))
	v2, _ := json.Marshal(map[string]any{
		"sessionId":      "local_22222222-2222-4222-8222-222222222222",
		"cliSessionId":   "22222222-2222-4222-8222-222222222222",
		"title":          "Continued Chat",
		"lastActivityAt": 2000,
	})
	harness.WriteFile(t, filepath.Join(accA, fileName), string(v2))

	actions, err := harness.SyncClaudeDesktop(
		context.Background(), p, env.Sys, false, false, 30, nil,
	)
	if err != nil {
		t.Fatalf("resurrect sync: %v", err)
	}

	if len(actions) != 1 || actions[0].Kind != "resurrect" || !actions[0].Conflict {
		t.Fatalf("expected conflict resurrect action, got %+v", actions)
	}

	if !harness.FileExists(filepath.Join(accB, fileName)) {
		t.Fatalf("expected revived chat restored to account B")
	}
}
