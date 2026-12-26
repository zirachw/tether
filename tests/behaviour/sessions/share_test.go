package sessions_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestShareCopiesCodexToClaudeAndLinksFork(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	repoDir := "/work/alpha"
	harness.CreateT3DB(t, p.T3DB(), "proj-alpha", repoDir)

	harness.WriteCodexRollout(t, p.CodexSessions(), "codex-1", repoDir, [][3]string{
		{"user", "Remember PINEAPPLE", "2026-12-19T11:00:00Z"},
		{"assistant", "Noted PINEAPPLE", "2026-12-19T11:00:05Z"},
	})

	ctx := context.Background()
	all := harness.GatherSessions(ctx, p, env.Cfg, nil)
	chosen := harness.SelectSessions(p, all, []string{"codex"}, nil)
	plans := harness.PlanShare(p, all, chosen, []string{"claude"})

	if len(plans) != 1 || plans[0].Status != "copy" {
		t.Fatalf("unexpected share plans: %+v", plans)
	}

	done, err := harness.ShareChats(ctx, p, env.Sys, env.Cfg, plans, nil)
	if err != nil || done[0].Status != "copy" {
		t.Fatalf("ShareChats failed: err=%v plans=%+v", err, done)
	}

	reloaded := harness.GatherSessions(ctx, p, env.Cfg, nil)
	reselected := harness.SelectSessions(p, reloaded, []string{"codex"}, nil)
	replan := harness.PlanShare(p, reloaded, reselected, []string{"claude"})

	if len(replan) != 1 || replan[0].Status != "skip" {
		t.Fatalf("expected repeat share to skip unchanged copy, got %+v", replan)
	}

	if _, err := harness.SyncT3Code(ctx, p, env.Sys, env.Cfg, false, nil); err != nil {
		t.Fatalf("t3 sync: %v", err)
	}

	if len(harness.QueryT3Threads(t, p.T3DB())) != 1 {
		t.Fatalf("expected uncontinued copy hidden in T3")
	}

	assertContinuedCopyLinksFork(t, env, reloaded, repoDir)
}

func TestShareKeepsMessageSentDuringWork(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	ctx := context.Background()

	harness.WriteClaudeTranscript(
		t, p.ClaudeProjects(), "-work-alpha", "33333333-3333-4333-8333-333333333333",
		"/work/alpha", "Fruit", [][3]string{
			{"user", "Remember PINEAPPLE", "2026-12-19T11:00:00Z"},
			{"queued prompt", "Add MANGO", "2026-12-19T11:00:02Z"},
			{"queued task-notification", "Build finished", "2026-12-19T11:00:03Z"},
			{"assistant", "Noted both", "2026-12-19T11:00:05Z"},
		},
	)

	all := harness.GatherSessions(ctx, p, env.Cfg, nil)
	plans := harness.PlanShare(p, all, all, []string{"codex"})

	if len(plans) != 1 {
		t.Fatalf("one Claude chat: got %d plans, want 1", len(plans))
	}

	var got []string
	for _, item := range plans[0].Texts[1:] {
		got = append(got, item.Role+" "+item.Text)
	}

	want := []string{"user Add MANGO", "assistant Noted both"}
	if !slices.Equal(got, want) {
		t.Fatalf("message sent during work: got %q after the first one, want %q", got, want)
	}
}

func TestShareToClaudeKeepsEveryMessage(t *testing.T) {
	step := strings.Repeat("a", 159) + "é and more"
	cases := map[string][][3]string{
		"long step with accent": {
			{"user", "Remember PINEAPPLE", "2026-12-01T10:00:00Z"},
			{"step", step, "2026-12-01T10:00:02Z"},
			{"assistant", "Noted PINEAPPLE", "2026-12-01T10:00:05Z"},
		},
		"message sent during reply": {
			{"user", "Remember PINEAPPLE", "2026-12-01T10:00:00Z"},
			{"assistant", "Noted PINEAPPLE", "2026-12-01T10:00:09Z"},
			{"user", "Add MANGO", "2026-12-01T10:00:05Z"},
			{"assistant", "Noted MANGO", "2026-12-01T10:00:12Z"},
		},
	}

	for name, messages := range cases {
		env := harness.NewEnv(t)
		p := env.Paths
		ctx := context.Background()

		harness.WriteCodexRollout(t, p.CodexSessions(), "chat-1", "/work/alpha", messages)

		all := harness.GatherSessions(ctx, p, env.Cfg, nil)
		plans := harness.PlanShare(p, all, all, []string{"claude"})

		done, err := harness.ShareChats(ctx, p, env.Sys, env.Cfg, plans, nil)
		if err != nil || len(done) != 1 || done[0].Status != "copy" {
			t.Errorf("%s: got %+v (%v), want one whole copy", name, done, err)
		}
	}
}

func TestSharedChatOpensWithMessageOfPerson(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths

	harness.WriteCodexRollout(t, p.CodexSessions(), "chat-1", "/work/alpha", [][3]string{
		{"step", "ls", "2026-12-01T10:00:00Z"},
		{"user", "Remember PINEAPPLE", "2026-12-01T10:00:02Z"},
	})

	all := harness.GatherSessions(context.Background(), p, env.Cfg, nil)
	texts := harness.PlanShare(p, all, all, []string{"claude"})[0].Texts

	if len(texts) != 3 || texts[0].Role != "user" || texts[2].Text != "Remember PINEAPPLE" {
		t.Fatalf("chat that opens with steps: got %+v, want note, steps, and message", texts)
	}
}

func assertContinuedCopyLinksFork(
	t *testing.T,
	env *harness.Env,
	reloaded []harness.NormalizedChat,
	repoDir string,
) {
	t.Helper()

	var claudeID string

	for _, s := range reloaded {
		if s.Driver == "claudeAgent" {
			claudeID = s.NativeID
		}
	}

	note := "Remember PINEAPPLE\n\n[Copied by tether from the Codex chat: Remember PINEAPPLE]"
	harness.WriteClaudeTranscript(
		t, env.Paths.ClaudeProjects(), "-work-alpha", claudeID, repoDir, "Remember PINEAPPLE",
		[][3]string{
			{"user", note, "2026-12-19T11:00:00Z"},
			{"assistant", "Noted PINEAPPLE", "2026-12-19T11:00:05Z"},
			{"user", "Now continue in Claude", "2026-12-19T11:05:00Z"},
		},
	)

	t3Actions, err := harness.SyncT3Code(
		context.Background(), env.Paths, env.Sys, env.Cfg, false, nil,
	)
	if err != nil || len(t3Actions) != 1 || t3Actions[0].Driver != "claudeAgent" {
		t.Fatalf("expected continued copy synced to T3, got err=%v actions=%+v", err, t3Actions)
	}

	after := harness.QueryT3Threads(t, env.Paths.T3DB())
	payload, _ := after[t3Actions[0].ThreadID]["payload"].(string)

	if !strings.Contains(payload, `"relationshipToParent":"fork"`) {
		t.Fatalf("expected T3 fork lineage on continued copy, got %s", payload)
	}
}

func TestGatherReadsOpenCodeSessions(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	harness.CreateOpenCodeDB(
		t, p.OpenCodeDB(), "ses_abc", "/work/oc", "OC Chat", "Hi OC", "Hello back",
	)

	all := harness.GatherSessions(context.Background(), p, env.Cfg, []string{"opencode"})
	if len(all) != 1 || all[0].Title != "OC Chat" {
		t.Fatalf("unexpected opencode sessions: %+v", all)
	}
}
