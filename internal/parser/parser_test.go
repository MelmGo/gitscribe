package parser

import (
	"regexp"
	"testing"

	"github.com/MelmGo/gitscribe/internal/git"
)

func TestParse(t *testing.T) {
	for _, tc := range []struct{ s, b, w string }{
		{"build(toolchain)!: require Go 1.23", "", "Breaking"}, {"build: update", "", "Other"},
		{"feat(ui): add", "", "Added"}, {"fix: crash", "", "Fixed"}, {"docs: a", "", "Changed"}, {"test: b", "", "Changed"}, {"chore: c", "", "Changed"}, {"refactor: d", "", "Changed"}, {"perf: e", "", "Changed"}, {"remove: legacy", "", "Removed"}, {"fix!: api", "", "Breaking"}, {"feat(a)!: break", "", "Breaking"}, {"oops", "details\nBREAKING CHANGE: api", "Breaking"}, {"random", "", "Other"}, {"Merge branch a", "", ""}, {"chore: release v1", "", ""},
	} {
		t.Run(tc.s, func(t *testing.T) {
			got := Parse([]git.Commit{{Subject: tc.s, Body: tc.b}}, []*regexp.Regexp{regexp.MustCompile("^Merge"), regexp.MustCompile("^chore: release")})
			if tc.w == "" && len(got) == 0 {
				return
			}
			if len(got) != 1 || got[0].Section != tc.w {
				t.Fatal(got)
			}
		})
	}
}
