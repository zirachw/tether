package rules_test

import (
	"path/filepath"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestAuditLessonsClassifiesCards(t *testing.T) {
	lessonsPath := filepath.Join(t.TempDir(), "lessons.md")
	content := harness.Dedent(
		"## L01 First",
		"",
		"> Keep rules checked.",
		"",
		"**Caught by** `file-order`, `manual-review`.",
	)
	harness.WriteFile(t, lessonsPath, content)

	audits := harness.AuditLessons(lessonsPath, harness.DefaultChecks())
	if len(audits) != 1 || !audits[0].Covered() || len(audits[0].Manual) != 1 {
		t.Fatalf("unexpected audit result: %+v", audits)
	}
}
