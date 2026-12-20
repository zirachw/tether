package sessions_test

import (
	"context"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestT3SyncCreatesUpdatesAndRevivesThreads(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	repoDir := "/work/demo"
	harness.CreateT3DB(t, p.T3DB(), "proj-1", repoDir)

	sid := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	harness.WriteClaudeTranscript(
		t, p.ClaudeProjects(), "demo", sid, repoDir, "Demo Chat", [][3]string{
			{"user", "Hello", "2026-12-19T10:00:00Z"},
			{"assistant", "Hi there", "2026-12-19T10:00:05Z"},
		})

	ctx := context.Background()

	actions, err := harness.SyncT3Code(ctx, p, env.Sys, env.Cfg, false, nil)
	if err != nil || len(actions) != 1 || actions[0].Kind != "create" {
		t.Fatalf("create sync: err=%v actions=%+v", err, actions)
	}

	threadID := actions[0].ThreadID
	if got := harness.QueryT3MessageCount(t, p.T3DB(), threadID); got != 2 {
		t.Fatalf("expected 2 projected messages, got %d", got)
	}

	harness.ExecSQL(
		t, p.T3DB(),
		"UPDATE orchestration_v2_projection_threads SET deleted_at = '2026-12-19T10:01:00Z'"+
			" WHERE thread_id = ?",
		threadID,
	)

	harness.WriteClaudeTranscript(
		t, p.ClaudeProjects(), "demo", sid, repoDir, "Demo Chat", [][3]string{
			{"user", "Hello", "2026-12-19T10:00:00Z"},
			{"assistant", "Hi there", "2026-12-19T10:00:05Z"},
			{"user", "One more question", "2026-12-19T10:02:00Z"},
		})

	revive, err := harness.SyncT3Code(ctx, p, env.Sys, env.Cfg, false, nil)
	if err != nil || len(revive) != 1 || revive[0].Kind != "resurrect" || !revive[0].Conflict {
		t.Fatalf("revive sync: err=%v actions=%+v", err, revive)
	}

	threads := harness.QueryT3Threads(t, p.T3DB())
	if threads[threadID]["deletedAt"] != "" {
		t.Fatalf("expected deleted_at cleared, got %+v", threads[threadID])
	}

	if got := harness.QueryT3MessageCount(t, p.T3DB(), threadID); got != 3 {
		t.Fatalf("expected 3 messages after revive, got %d", got)
	}
}
