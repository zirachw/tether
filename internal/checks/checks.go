package checks

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/zirachw/tether/internal/config"
)

type Finding struct {
	Path    string
	Line    int
	Rule    string
	Message string
}

type CheckSpec struct {
	Rule        string
	Enabled     bool
	Description string
}

var (
	skipDirs = map[string]bool{
		"__pycache__":  true,
		".git":         true,
		".venv":        true,
		"venv":         true,
		"node_modules": true,
		"build":        true,
		"dist":         true,
		".ruff_cache":  true,
		"tmp":          true,
		"vendor":       true,
	}

	snakeArticlesRe = regexp.MustCompile(`(?:^|_)(?:a|an|the)(?:_|$)`)

	goCoreImpureImports = map[string]bool{
		"os/exec":      true,
		"net/http":     true,
		"math/rand":    true,
		"math/rand/v2": true,
		"crypto/rand":  true,
	}

	goCoreImpureCalls = map[string]bool{
		"Now":       true,
		"Getenv":    true,
		"LookupEnv": true,
	}
)

func Describe(cfg config.ChecksConfig) []CheckSpec {
	return []CheckSpec{
		{
			Rule:        "file-order",
			Enabled:     cfg.FileOrder,
			Description: "Enforce imports, types, constants, variables, then functions order",
		},
		{
			Rule:    "test-naming",
			Enabled: cfg.TestNaming,
			Description: fmt.Sprintf(
				"Require test names under %d chars without articles", cfg.MaxTestNameLength,
			),
		},
		{
			Rule:        "no-sleep-tests",
			Enabled:     cfg.NoSleepTests,
			Description: "Disallow time.Sleep / time.sleep inside test files",
		},
		{
			Rule:        "safety-hygiene",
			Enabled:     cfg.SafetyHygiene,
			Description: "Block bare except, eval/exec, and external commands without timeout",
		},
		{
			Rule:        "core-purity",
			Enabled:     cfg.CorePurity,
			Description: "Block clock, env, RNG, network, and subprocess calls inside core/",
		},
	}
}

func Run(targets []string, cfg config.ChecksConfig, only map[string]bool) []Finding {
	files := iterSourceFiles(targets)

	var findings []Finding

	for _, file := range files {
		findings = append(findings, CheckFile(file, cfg, only)...)
	}

	return findings
}

func CheckFile(filePath string, cfg config.ChecksConfig, only map[string]bool) []Finding {
	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".go":
		return checkGoFile(filePath, cfg, only)
	case ".py":
		return checkPythonFile(filePath, cfg, only)
	default:
		return nil
	}
}

func ruleEnabled(name string, flag bool, only map[string]bool) bool {
	if !flag {
		return false
	}

	return len(only) == 0 || only[name]
}

func iterSourceFiles(targets []string) []string {
	var found []string

	for _, target := range targets {
		info, err := os.Stat(target)
		if err != nil {
			continue
		}

		if !info.IsDir() {
			ext := strings.ToLower(filepath.Ext(target))
			if ext == ".go" || ext == ".py" {
				found = append(found, target)
			}

			continue
		}

		_ = filepath.WalkDir(target, func(curr string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}

			if d.IsDir() {
				if curr != target && skipDirs[d.Name()] {
					return filepath.SkipDir
				}

				return nil
			}

			ext := strings.ToLower(filepath.Ext(d.Name()))
			if ext == ".go" || ext == ".py" {
				found = append(found, curr)
			}

			return nil
		})
	}

	sort.Strings(found)

	return found
}

func isCorePath(filePath string) bool {
	parts := strings.Split(filepath.ToSlash(filePath), "/")
	for _, part := range parts {
		if part == "core" {
			return true
		}
	}

	return false
}

func isGoTestFile(filePath string) bool {
	return strings.HasSuffix(filepath.Base(filePath), "_test.go")
}

func checkGoFile(filePath string, cfg config.ChecksConfig, only map[string]bool) []Finding {
	fset := token.NewFileSet()

	file, err := parser.ParseFile(fset, filePath, nil, 0)
	if err != nil {
		return []Finding{{Path: filePath, Line: 1, Rule: "parse-error", Message: err.Error()}}
	}

	var findings []Finding

	if ruleEnabled("file-order", cfg.FileOrder, only) {
		findings = append(findings, checkGoOrder(filePath, fset, file)...)
	}

	if ruleEnabled("test-naming", cfg.TestNaming, only) && isGoTestFile(filePath) {
		findings = append(
			findings, checkGoTestNaming(filePath, fset, file, cfg.MaxTestNameLength)...,
		)
	}

	if ruleEnabled("no-sleep-tests", cfg.NoSleepTests, only) && isGoTestFile(filePath) {
		findings = append(findings, checkGoNoSleep(filePath, fset, file)...)
	}

	if ruleEnabled("safety-hygiene", cfg.SafetyHygiene, only) {
		findings = append(findings, checkGoSafety(filePath, fset, file)...)
	}

	if ruleEnabled("core-purity", cfg.CorePurity, only) &&
		isCorePath(filePath) && !isGoTestFile(filePath) {
		findings = append(findings, checkGoCorePurity(filePath, fset, file)...)
	}

	return findings
}

func checkGoOrder(filePath string, fset *token.FileSet, file *ast.File) []Finding {
	ranks := map[token.Token]int{
		token.IMPORT: 0,
		token.TYPE:   1,
		token.CONST:  2,
		token.VAR:    3,
	}

	var findings []Finding

	highest := -1

	for _, decl := range file.Decls {
		rank := 4
		kind := "func"

		if gen, ok := decl.(*ast.GenDecl); ok {
			if r, exists := ranks[gen.Tok]; exists {
				rank = r
				kind = strings.ToLower(gen.Tok.String())
			}
		}

		if rank < highest {
			findings = append(findings, Finding{
				Path: filePath,
				Line: fset.Position(decl.Pos()).Line,
				Rule: "file-order",
				Message: fmt.Sprintf(
					"%s declared out of order (expected imports, types, consts, vars, funcs)",
					kind,
				),
			})
		} else {
			highest = rank
		}
	}

	return findings
}

func checkGoTestNaming(filePath string, fset *token.FileSet, file *ast.File, maxLen int) []Finding {
	var findings []Finding

	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") {
			continue
		}

		name := fn.Name.Name
		line := fset.Position(fn.Pos()).Line

		if len(name) > maxLen {
			findings = append(findings, Finding{
				Path:    filePath,
				Line:    line,
				Rule:    "test-naming",
				Message: fmt.Sprintf("%s is %d chars (max %d)", name, len(name), maxLen),
			})
		}

		if hasGoNameArticle(strings.TrimPrefix(name, "Test")) {
			findings = append(findings, Finding{
				Path:    filePath,
				Line:    line,
				Rule:    "test-naming",
				Message: fmt.Sprintf("%s contains an article (a, an, the)", name),
			})
		}
	}

	return findings
}

func hasGoNameArticle(body string) bool {
	if snakeArticlesRe.MatchString(strings.ToLower(body)) {
		return true
	}

	words := splitCamelWords(body)
	for _, word := range words {
		lower := strings.ToLower(word)
		if lower == "a" || lower == "an" || lower == "the" {
			return true
		}
	}

	return false
}

func splitCamelWords(raw string) []string {
	var words []string

	runes := []rune(raw)
	start := 0

	for i := 1; i < len(runes); i++ {
		if runes[i] == '_' {
			if i > start {
				words = append(words, string(runes[start:i]))
			}

			start = i + 1

			continue
		}

		if unicode.IsUpper(runes[i]) && (unicode.IsLower(runes[i-1]) ||
			(i+1 < len(runes) && unicode.IsLower(runes[i+1]))) {
			if i > start {
				words = append(words, string(runes[start:i]))
			}

			start = i
		}
	}

	if start < len(runes) {
		words = append(words, string(runes[start:]))
	}

	return words
}

func checkGoNoSleep(filePath string, fset *token.FileSet, file *ast.File) []Finding {
	var findings []Finding

	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}

		sel, ok := call.Fun.(*ast.SelectorExpr)
		if ok && sel.Sel.Name == "Sleep" {
			findings = append(findings, Finding{
				Path:    filePath,
				Line:    fset.Position(call.Pos()).Line,
				Rule:    "no-sleep-tests",
				Message: "avoid Sleep in tests, use deterministic barriers or checkpoints",
			})
		}

		return true
	})

	return findings
}

func checkGoSafety(filePath string, fset *token.FileSet, file *ast.File) []Finding {
	var findings []Finding

	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}

		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}

		ident, ok := sel.X.(*ast.Ident)
		if ok && ident.Name == "exec" && sel.Sel.Name == "Command" {
			findings = append(findings, Finding{
				Path:    filePath,
				Line:    fset.Position(call.Pos()).Line,
				Rule:    "safety-hygiene",
				Message: "use exec.CommandContext with a timeout instead of exec.Command",
			})
		}

		return true
	})

	return findings
}

func checkGoCorePurity(filePath string, fset *token.FileSet, file *ast.File) []Finding {
	var findings []Finding

	for _, imp := range file.Imports {
		val := strings.Trim(imp.Path.Value, `"`)
		if goCoreImpureImports[val] {
			findings = append(findings, Finding{
				Path:    filePath,
				Line:    fset.Position(imp.Pos()).Line,
				Rule:    "core-purity",
				Message: fmt.Sprintf("avoid importing %s inside pure core/", val),
			})
		}
	}

	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if ok && goCoreImpureCalls[sel.Sel.Name] {
			findings = append(findings, Finding{
				Path: filePath,
				Line: fset.Position(sel.Pos()).Line,
				Rule: "core-purity",
				Message: fmt.Sprintf(
					"inject %s from the shell instead of calling it in core/", sel.Sel.Name,
				),
			})
		}

		return true
	})

	return findings
}
