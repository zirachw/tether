package sessions

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

type ReviewItem struct {
	Key      string
	Kind     string
	Harness  string
	Label    string
	Conflict bool
}

var tagLabels = map[string]string{
	"create":    "add",
	"copy":      "add",
	"update":    "mod",
	"archive":   "archive",
	"delete":    "del",
	"resurrect": "revive",
}

func FormatTag(item ReviewItem) string {
	tag, ok := tagLabels[item.Kind]
	if !ok {
		tag = item.Kind
	}

	if item.Conflict {
		return "conflict/" + tag
	}

	return tag
}

func ParseSelection(raw string, total int) (map[int]bool, bool) {
	text := strings.ToLower(strings.TrimSpace(raw))
	if text == "a" || text == "all" {
		out := make(map[int]bool, total)
		for i := 1; i <= total; i++ {
			out[i] = true
		}

		return out, true
	}

	if text == "n" || text == "none" || text == "q" || text == "quit" {
		return map[int]bool{}, true
	}

	picked := map[int]bool{}

	for _, token := range strings.Split(text, ",") {
		part := strings.TrimSpace(token)
		if part == "" {
			continue
		}

		if !parseSelectionPart(part, total, picked) {
			return nil, false
		}
	}

	return picked, true
}

func parseSelectionPart(part string, total int, picked map[int]bool) bool {
	if strings.Contains(part, "-") {
		loStr, hiStr, ok := strings.Cut(part, "-")
		lo, errLo := strconv.Atoi(loStr)
		hi, errHi := strconv.Atoi(hiStr)

		if !ok || errLo != nil || errHi != nil || lo < 1 || hi > total || lo > hi {
			return false
		}

		for i := lo; i <= hi; i++ {
			picked[i] = true
		}

		return true
	}

	idx, err := strconv.Atoi(part)
	if err != nil || idx < 1 || idx > total {
		return false
	}

	picked[idx] = true

	return true
}

func StepThrough(
	items []ReviewItem,
	inputFn func(string) string,
	outputFn func(string),
) map[string]bool {
	approved := map[string]bool{}

	for idx, item := range items {
		tag := FormatTag(item)

		question := "Apply?"
		if item.Conflict {
			question = "Keep/resurrect continued work?"
		}

		prompt := fmt.Sprintf(
			"  [%d/%d] [%s] (%s) %s\n  %s [y]es / [n]o / [a]ll remaining / [q]uit: ",
			idx+1, len(items), tag, item.Harness, item.Label, question,
		)
		answer := strings.ToLower(strings.TrimSpace(inputFn(prompt)))

		if answer == "a" || answer == "all" {
			for _, rest := range items[idx:] {
				approved[rest.Key] = true
			}

			break
		}

		if answer == "q" || answer == "quit" {
			break
		}

		if answer == "y" || answer == "yes" || answer == "k" || answer == "keep" {
			approved[item.Key] = true
		}
	}

	outputFn(fmt.Sprintf("choose: approved %d of %d action(s)", len(approved), len(items)))

	return approved
}

func ChooseItems(
	items []ReviewItem,
	inputFn func(string) string,
	outputFn func(string),
) map[string]bool {
	if len(items) == 0 {
		return map[string]bool{}
	}

	outputFn(fmt.Sprintf("Planned session actions (%d):", len(items)))

	for idx, item := range items {
		line := fmt.Sprintf(
			"  %2d. [%-15s] (%s) %s", idx+1, FormatTag(item), item.Harness, item.Label,
		)
		outputFn(line)
	}

	answer := strings.ToLower(strings.TrimSpace(
		inputFn("Apply [a]ll, [n]one, [s]tep through, or pick numbers (e.g. 1,3-5): "),
	))
	if answer == "s" || answer == "step" {
		return StepThrough(items, inputFn, outputFn)
	}

	picked, ok := ParseSelection(answer, len(items))
	if !ok {
		outputFn("choose: invalid selection, applying nothing")

		return map[string]bool{}
	}

	nums := make([]int, 0, len(picked))
	for n := range picked {
		nums = append(nums, n)
	}

	sort.Ints(nums)

	approved := make(map[string]bool, len(nums))
	for _, n := range nums {
		approved[items[n-1].Key] = true
	}

	outputFn(fmt.Sprintf("choose: approved %d of %d action(s)", len(approved), len(items)))

	return approved
}
