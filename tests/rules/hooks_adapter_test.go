package rules_test

import (
	"context"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestAntigravityPreCommandUsesGate(t *testing.T) {
	ev := map[string]any{
		"cwd":      ".",
		"toolCall": map[string]any{"args": map[string]any{"CommandLine": "git push origin main"}},
	}

	res := harness.HandleAgyPreCommand(context.Background(), ev, "")
	if res["decision"] != "ask" {
		t.Fatalf("expected ask decision, got %+v", res)
	}
}
