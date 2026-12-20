package harnesses

import (
	"maps"
	"slices"
	"strings"
)

func firstTitleLine(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "Untitled thread"
	}

	line, _, _ := strings.Cut(trimmed, "\n")
	line = strings.TrimSpace(line)

	if len(line) > 120 {
		return line[:120]
	}

	if line == "" {
		return "Untitled thread"
	}

	return line
}

func unionMapKeys[V1 any, V2 any](a map[string]V1, b map[string]V2) []string {
	seen := make(map[string]bool, len(a)+len(b))

	for k := range a {
		seen[k] = true
	}

	for k := range b {
		seen[k] = true
	}

	return slices.Sorted(maps.Keys(seen))
}
