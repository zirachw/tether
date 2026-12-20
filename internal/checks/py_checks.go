package checks

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/zirachw/tether/internal/config"
)

type pyScanContext struct {
	filePath string
	lines    []string
	cfg      config.ChecksConfig
	only     map[string]bool
	testFile bool
	coreFile bool
}

var (
	pyTestDefRe      = regexp.MustCompile(`^\s*(?:async\s+)?def\s+(test_[A-Za-z0-9_]+)\s*\(`)
	pySleepRe        = regexp.MustCompile(`\.\s*sleep\s*\(`)
	pyBareExceptRe   = regexp.MustCompile(`^\s*except\s*:`)
	pyForbiddenRe    = regexp.MustCompile(`\b(eval|exec)\s*\(`)
	pySubprocessRe   = regexp.MustCompile(`\bsubprocess\.run\s*\(`)
	pyImportRe       = regexp.MustCompile(`^\s*(?:import|from)\s+([A-Za-z0-9_]+)`)
	pyCoreImpureAttr = regexp.MustCompile(`\.(now|utcnow|today|time|monotonic|environ|getenv)\b`)

	pyCoreImpureMods = map[string]bool{
		"random":     true,
		"secrets":    true,
		"subprocess": true,
		"urllib":     true,
		"requests":   true,
		"httpx":      true,
	}
)

func isPyTestFile(filePath string) bool {
	if strings.HasPrefix(filepath.Base(filePath), "test_") {
		return true
	}

	for _, part := range strings.Split(filepath.ToSlash(filePath), "/") {
		if part == "tests" {
			return true
		}
	}

	return false
}

func checkPythonFile(filePath string, cfg config.ChecksConfig, only map[string]bool) []Finding {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return []Finding{{Path: filePath, Line: 1, Rule: "parse-error", Message: err.Error()}}
	}

	testFile := isPyTestFile(filePath)
	sc := pyScanContext{
		filePath: filePath,
		lines:    strings.Split(string(raw), "\n"),
		cfg:      cfg,
		only:     only,
		testFile: testFile,
		coreFile: isCorePath(filePath) && !testFile,
	}

	var findings []Finding

	highestOrder := -1
	inTriple := ""

	for idx, rawLine := range sc.lines {
		line := strings.TrimRight(rawLine, "\r")
		if inTriple != "" {
			if strings.Contains(line, inTriple) {
				inTriple = ""
			}

			continue
		}

		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		inTriple = openingTripleQuote(trimmed)
		code := stripPyComment(line)
		lineNo := idx + 1

		finding, nextOrder := checkPyOrder(sc, line, trimmed, lineNo, highestOrder)
		if finding != nil {
			findings = append(findings, *finding)
		} else {
			highestOrder = nextOrder
		}

		findings = append(findings, checkPyLineRules(sc, idx, lineNo, code)...)
	}

	return findings
}

func openingTripleQuote(trimmed string) string {
	for _, quote := range []string{`"""`, `'''`} {
		if strings.Count(trimmed, quote)%2 == 1 {
			return quote
		}
	}

	return ""
}

func checkPyOrder(
	sc pyScanContext,
	line string,
	trimmed string,
	lineNo int,
	highestOrder int,
) (*Finding, int) {
	if !ruleEnabled("file-order", sc.cfg.FileOrder, sc.only) {
		return nil, highestOrder
	}

	if len(line) == 0 || line[0] == ' ' || line[0] == '\t' {
		return nil, highestOrder
	}

	rank, kind := classifyPyTopLevel(trimmed)
	if rank < 0 {
		return nil, highestOrder
	}

	if rank < highestOrder {
		msg := fmt.Sprintf(
			"%s declared out of order (expected imports, types, constants, functions)",
			kind,
		)

		return &Finding{Path: sc.filePath, Line: lineNo, Rule: "file-order", Message: msg},
			highestOrder
	}

	return nil, rank
}

func checkPyLineRules(sc pyScanContext, idx int, lineNo int, code string) []Finding {
	var findings []Finding

	if ruleEnabled("test-naming", sc.cfg.TestNaming, sc.only) && sc.testFile {
		findings = append(findings, checkPyTestName(sc, lineNo, code)...)
	}

	if ruleEnabled("no-sleep-tests", sc.cfg.NoSleepTests, sc.only) &&
		sc.testFile && pySleepRe.MatchString(code) {
		findings = append(findings, Finding{
			Path:    sc.filePath,
			Line:    lineNo,
			Rule:    "no-sleep-tests",
			Message: "avoid sleep in tests, use deterministic barriers or checkpoints",
		})
	}

	if ruleEnabled("safety-hygiene", sc.cfg.SafetyHygiene, sc.only) {
		findings = append(findings, checkPySafety(sc, idx, lineNo, code)...)
	}

	if ruleEnabled("core-purity", sc.cfg.CorePurity, sc.only) && sc.coreFile {
		findings = append(findings, checkPyCorePurity(sc, lineNo, code)...)
	}

	return findings
}

func checkPyTestName(sc pyScanContext, lineNo int, code string) []Finding {
	match := pyTestDefRe.FindStringSubmatch(code)
	if match == nil {
		return nil
	}

	var findings []Finding

	name := match[1]

	if len(name) > sc.cfg.MaxTestNameLength {
		findings = append(findings, Finding{
			Path: sc.filePath,
			Line: lineNo,
			Rule: "test-naming",
			Message: fmt.Sprintf(
				"%s is %d chars (max %d)", name, len(name), sc.cfg.MaxTestNameLength,
			),
		})
	}

	if snakeArticlesRe.MatchString(strings.TrimPrefix(name, "test_")) {
		findings = append(findings, Finding{
			Path:    sc.filePath,
			Line:    lineNo,
			Rule:    "test-naming",
			Message: fmt.Sprintf("%s contains an article (a, an, the)", name),
		})
	}

	return findings
}

func checkPySafety(sc pyScanContext, idx int, lineNo int, code string) []Finding {
	var findings []Finding

	if pyBareExceptRe.MatchString(code) {
		findings = append(findings, Finding{
			Path:    sc.filePath,
			Line:    lineNo,
			Rule:    "safety-hygiene",
			Message: "avoid bare except, catch explicit exception types",
		})
	}

	if match := pyForbiddenRe.FindStringSubmatch(code); match != nil {
		findings = append(findings, Finding{
			Path:    sc.filePath,
			Line:    lineNo,
			Rule:    "safety-hygiene",
			Message: fmt.Sprintf("avoid dynamic code execution via %s()", match[1]),
		})
	}

	if pySubprocessRe.MatchString(code) && !hasPyCallTimeout(sc.lines, idx) {
		findings = append(findings, Finding{
			Path:    sc.filePath,
			Line:    lineNo,
			Rule:    "safety-hygiene",
			Message: "subprocess.run() call is missing a timeout argument",
		})
	}

	return findings
}

func checkPyCorePurity(sc pyScanContext, lineNo int, code string) []Finding {
	var findings []Finding

	if match := pyImportRe.FindStringSubmatch(code); match != nil && pyCoreImpureMods[match[1]] {
		findings = append(findings, Finding{
			Path:    sc.filePath,
			Line:    lineNo,
			Rule:    "core-purity",
			Message: fmt.Sprintf("avoid importing %s inside pure core/", match[1]),
		})
	}

	if match := pyCoreImpureAttr.FindStringSubmatch(code); match != nil {
		findings = append(findings, Finding{
			Path: sc.filePath,
			Line: lineNo,
			Rule: "core-purity",
			Message: fmt.Sprintf(
				"inject %s from the shell instead of calling it in core/", match[1],
			),
		})
	}

	return findings
}

func classifyPyTopLevel(trimmed string) (int, string) {
	if strings.HasPrefix(trimmed, "import ") || strings.HasPrefix(trimmed, "from ") {
		return 0, "import"
	}

	if strings.HasPrefix(trimmed, "class ") {
		return 1, "type"
	}

	if strings.HasPrefix(trimmed, "def ") || strings.HasPrefix(trimmed, "async def ") {
		return 3, "func"
	}

	if strings.HasPrefix(trimmed, "@") || strings.HasPrefix(trimmed, "if ") {
		return -1, ""
	}

	if eq := strings.Index(trimmed, "="); eq > 0 && !strings.HasPrefix(trimmed[eq:], "==") {
		rhs := strings.TrimSpace(trimmed[eq+1:])
		if strings.HasPrefix(rhs, "Literal[") {
			return 1, "type"
		}

		lhs := strings.TrimSpace(trimmed[:eq])
		if !strings.ContainsAny(lhs, "()[]") {
			return 2, "const"
		}
	}

	return -1, ""
}

func stripPyComment(line string) string {
	inSingle := false
	inDouble := false

	for i := 0; i < len(line); i++ {
		ch := line[i]
		if ch == '\\' && (inSingle || inDouble) {
			i++

			continue
		}

		if ch == '\'' && !inDouble {
			inSingle = !inSingle
		} else if ch == '"' && !inSingle {
			inDouble = !inDouble
		} else if ch == '#' && !inSingle && !inDouble {
			return line[:i]
		}
	}

	return line
}

func hasPyCallTimeout(lines []string, startIdx int) bool {
	depth := 0
	started := false

	for i := startIdx; i < len(lines) && i < startIdx+20; i++ {
		part := stripPyComment(lines[i])
		if strings.Contains(part, "timeout=") || strings.Contains(part, "timeout =") {
			return true
		}

		for _, ch := range part {
			if ch == '(' {
				depth++
				started = true
			} else if ch == ')' && started {
				depth--
				if depth <= 0 {
					return false
				}
			}
		}
	}

	return false
}
