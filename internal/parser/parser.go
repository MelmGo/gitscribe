package parser

import (
	"regexp"
	"strings"

	"github.com/MelmGo/gitscribe/internal/git"
)

type Change struct {
	git.Commit
	Type    string `json:"type"`
	Section string `json:"section"`
	Text    string `json:"text"`
}

var header = regexp.MustCompile(`^([a-zA-Z]+)(\([^)]+\))?(!)?: (.+)$`)
var breakingHeader = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]*(\([^)]+\))?!: .+`)
var breaking = regexp.MustCompile(`(?m)^BREAKING[ -]CHANGE:`)

func Parse(commits []git.Commit, ignore []*regexp.Regexp) []Change {
	out := []Change{}
next:
	for _, c := range commits {
		for _, r := range ignore {
			if r.MatchString(c.Subject) {
				continue next
			}
		}
		x := Change{c, "other", "Other", c.Subject}
		m := header.FindStringSubmatch(c.Subject)
		if m != nil {
			typ := strings.ToLower(m[1])
			switch typ {
			case "feat":
				x.Section = "Added"
			case "fix":
				x.Section = "Fixed"
			case "remove", "revert":
				x.Section = "Removed"
			case "docs", "chore", "refactor", "perf", "test":
				x.Section = "Changed"
			}
			if x.Section != "Other" {
				x.Type, x.Text = typ, m[4]
			}
		}
		if breakingHeader.MatchString(c.Subject) || breaking.MatchString(c.Body) || breaking.MatchString(c.Subject) {
			x.Section = "Breaking"
		}
		if x.Text == "" {
			x.Text = "(empty subject)"
		}
		out = append(out, x)
	}
	return out
}
