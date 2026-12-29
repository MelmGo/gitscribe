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
var breaking = regexp.MustCompile(`^BREAKING[ -]CHANGE:`)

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
		_, hasFooter := BreakingFooter(c.Body)
		if breakingHeader.MatchString(c.Subject) || hasFooter || breaking.MatchString(c.Subject) {
			x.Section = "Breaking"
		}
		if x.Text == "" {
			x.Text = "(empty subject)"
		}
		out = append(out, x)
	}
	return out
}

var fenceLine = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")

// BreakingFooter returns the first nonempty description and whether any
// breaking marker occurs outside fenced code, even one without a description.
func BreakingFooter(body string) (string, bool) {
	var fence string
	found := false
	for body != "" {
		var line string
		line, body, _ = strings.Cut(body, "\n")
		if m := fenceLine.FindStringSubmatch(line); m != nil {
			marker, tail := m[1], m[2]
			if fence == "" {
				if marker[0] != '`' || !strings.Contains(tail, "`") {
					fence = marker
				}
			} else if strings.HasPrefix(marker, fence) && strings.Trim(tail, " \t\r") == "" {
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		if prefix := breaking.FindString(line); prefix != "" {
			found = true
			if description := strings.TrimSpace(line[len(prefix):]); description != "" {
				return description, true
			}
		}
	}
	return "", found
}
