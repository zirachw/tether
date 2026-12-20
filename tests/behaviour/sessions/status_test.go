package sessions_test

import (
	"context"
	"strings"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestStatusCountsOpenCodeSessions(t *testing.T) {
	env := harness.NewEnv(t)
	p := env.Paths
	harness.CreateOpenCodeDB(
		t, p.OpenCodeDB(), "ses_abc", "/work/oc", "OC Chat", "Hi OC", "Hello back",
	)

	rendered := harness.RenderStatus(context.Background(), p, env.Sys)
	if !strings.Contains(rendered, "OpenCode: present (sessions=1)") {
		t.Fatalf("unexpected status output:\n%s", rendered)
	}
}
