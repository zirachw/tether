package rules_test

import (
	"path/filepath"
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestChecksCatchGoAndPythonViolations(t *testing.T) {
	dir := t.TempDir()
	badGo := filepath.Join(dir, "core", "bad_test.go")
	goSrc := harness.Dedent(
		"package core",
		"",
		`import "time"`,
		"",
		"func helper() {}",
		"",
		"type LateType struct{}",
		"",
		"func TestTheVeryLongFunctionNameExceedingFiftyCharactersLimit(t *testing.T) {",
		"\ttime.Sleep(time.Millisecond)",
		"}",
	)
	harness.WriteFile(t, badGo, goSrc)

	badPy := filepath.Join(dir, "test_bad.py")
	pySrc := harness.Dedent(
		"import subprocess",
		"",
		"def test_the_slow():",
		"    time.sleep(1)",
		"    try:",
		"        subprocess.run(['ls'])",
		"    except:",
		"        pass",
	)
	harness.WriteFile(t, badPy, pySrc)

	findings := harness.RunChecks([]string{dir}, harness.DefaultChecks(), nil)
	rules := map[string]bool{}

	for _, f := range findings {
		rules[f.Rule] = true
	}

	for _, want := range []string{"file-order", "test-naming", "no-sleep-tests", "safety-hygiene"} {
		if !rules[want] {
			t.Errorf("missing expected rule %q in findings: %+v", want, findings)
		}
	}
}
