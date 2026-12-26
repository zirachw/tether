package sessions_test

import (
	"context"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestShareCopiesCodexToAntigravity(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	harness.CreateAgyRoot(t, p.AntigravityData(), "", "", 0, "", "")

	turns := [][3]string{
		{"user", "Remember PINEAPPLE", "2026-12-19T11:00:00Z"},
		{"assistant", "Noted PINEAPPLE", "2026-12-19T11:00:05Z"},
	}
	harness.WriteCodexRollout(t, p.CodexSessions(), "codex-1", "/work/alpha", turns)

	first := shareToAntigravity(t, env)
	if first.Status != "copy" {
		t.Fatalf("expected new copy, got %+v", first)
	}

	if again := shareToAntigravity(t, env); again.Status != "skip" {
		t.Fatalf("expected unchanged copy to be skipped, got %+v", again)
	}

	turns = append(turns, [3]string{"user", "Add MANGO", "2026-12-19T11:01:00Z"})
	harness.WriteCodexRollout(t, p.CodexSessions(), "codex-1", "/work/alpha", turns)

	if grown := shareToAntigravity(t, env); grown.Status != "update" {
		t.Fatalf("expected grown original to update copy, got %+v", grown)
	}

	chats := antigravityChats(env)
	if len(chats) != 1 || len(chats[0].Messages) != 3 || chats[0].CWD != "/work/alpha" {
		t.Fatalf("unexpected Antigravity chats: %+v", chats)
	}

	harness.ContinueAgyChat(t, p.AntigravityData(), chats[0].NativeID, 3, "Continue here")

	if kept := shareToAntigravity(t, env); kept.Status != "skip" {
		t.Fatalf("expected continued copy to stay untouched, got %+v", kept)
	}

	continued := antigravityChats(env)[0].Messages
	if len(continued) != 4 || continued[3].Text != "Continue here" {
		t.Fatalf("expected copied and new messages, got %+v", continued)
	}
}

func TestUnchangedAntigravityChatIsCopiedOnce(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	ctx := context.Background()

	harness.CreateAgyRoot(
		t, p.AntigravityData(), "agy-1", "Fruit", 3, "2026-12-19T10:00:00Z", "/work/alpha",
	)
	harness.WriteAgyTranscript(
		t, p.AntigravityData(), "agy-1",
		`{"type":"USER_INPUT","step_index":0,"content":"Remember PINEAPPLE"}`,
		`{"type":"PLANNER_RESPONSE","step_index":1,"tool_calls":[{"name":"run_command",`+
			`"args":{"A":"one","B":"two","C":"three","D":"four","E":"five","F":"six"}}]}`,
		`{"type":"PLANNER_RESPONSE","step_index":2,"response":"Noted PINEAPPLE"}`,
	)

	for round, want := range []string{"copy", "skip", "skip", "skip", "skip", "skip"} {
		all := harness.GatherSessions(ctx, p, env.Cfg, nil)
		chosen := harness.SelectSessions(p, all, []string{"antigravity"}, nil)
		plans := harness.PlanShare(p, all, chosen, []string{"claude"})

		done, err := harness.ShareChats(ctx, p, env.Sys, env.Cfg, plans, nil)
		if err != nil || len(done) != 1 || done[0].Status != want {
			t.Fatalf("share %d of unchanged chat: got %+v (%v), want %s", round+1, done, err, want)
		}
	}
}

func TestShareLeavesRunningAntigravityUntouched(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	env.Sys.AgyPIDs = []int{42}

	harness.CreateAgyRoot(t, p.AntigravityData(), "", "", 0, "", "")
	harness.WriteCodexRollout(t, p.CodexSessions(), "codex-1", "/work/alpha", [][3]string{
		{"user", "Remember PINEAPPLE", "2026-12-19T11:00:00Z"},
	})

	ctx := context.Background()
	all := harness.GatherSessions(ctx, p, env.Cfg, nil)
	plans := harness.PlanShare(p, all, all, []string{"antigravity"})

	if _, err := harness.ShareChats(ctx, p, env.Sys, env.Cfg, plans, nil); err == nil {
		t.Fatal("expected share to stop while Antigravity is running")
	}

	if chats := antigravityChats(env); len(chats) != 0 {
		t.Fatalf("expected no copy, got %+v", chats)
	}
}

func shareToAntigravity(t *testing.T, env *harness.Env) harness.SharePlan {
	t.Helper()

	ctx := context.Background()
	all := harness.GatherSessions(ctx, env.Paths, env.Cfg, nil)
	chosen := harness.SelectSessions(env.Paths, all, []string{"codex"}, nil)
	plans := harness.PlanShare(env.Paths, all, chosen, []string{"antigravity"})

	done, err := harness.ShareChats(ctx, env.Paths, env.Sys, env.Cfg, plans, nil)
	if err != nil || len(done) != 1 {
		t.Fatalf("share to Antigravity: err=%v plans=%+v", err, done)
	}

	return done[0]
}

func antigravityChats(env *harness.Env) []harness.NormalizedChat {
	return harness.GatherSessions(
		context.Background(), env.Paths, env.Cfg, []string{"antigravity"},
	)
}
