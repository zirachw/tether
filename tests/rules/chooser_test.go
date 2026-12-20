package rules_test

import (
	"testing"

	"github.com/zirachw/tether/tests/harness"
)

func TestParseSelectionHandlesRangesAndInvalid(t *testing.T) {
	cases := []struct {
		raw   string
		total int
		ok    bool
		want  []int
	}{
		{raw: "all", total: 3, ok: true, want: []int{1, 2, 3}},
		{raw: "none", total: 3, ok: true, want: nil},
		{raw: "1,3-4", total: 5, ok: true, want: []int{1, 3, 4}},
		{raw: "0", total: 3, ok: false},
		{raw: "3-1", total: 3, ok: false},
		{raw: "abc", total: 3, ok: false},
	}

	for _, tc := range cases {
		got, ok := harness.ParseSelection(tc.raw, tc.total)
		if ok != tc.ok {
			t.Errorf("ParseSelection(%q) ok = %v, want %v", tc.raw, ok, tc.ok)

			continue
		}

		if len(got) != len(tc.want) {
			t.Errorf("ParseSelection(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}
