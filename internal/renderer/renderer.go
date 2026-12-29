package renderer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"text/template"

	"github.com/MelmGo/gitscribe/internal/llm"
	"github.com/MelmGo/gitscribe/internal/parser"
)

type Release struct {
	Version string          `json:"version"`
	Commits []parser.Change `json:"commits"`
	Notes   []llm.Note      `json:"notes"`
}

func Offline(version string, changes []parser.Change) Release {
	r := Release{version, changes, []llm.Note{}}
	for _, x := range changes {
		r.Notes = append(r.Notes, llm.Note{Section: x.Section, Text: x.Text, SHAs: []string{x.Short}})
	}
	return r
}

var heading = regexp.MustCompile("(?m)^##[ \\t]+")

func Render(r Release, format, path string, old []byte) ([]byte, error) {
	var b bytes.Buffer
	switch format {
	case "json":
		var history []json.RawMessage
		if len(old) > 0 && (json.Unmarshal(old, &history) != nil || history == nil) {
			return nil, errors.New("expected JSON release array")
		}
		data, e := json.Marshal(r)
		if e != nil {
			return nil, e
		}
		out, e := json.MarshalIndent(append([]json.RawMessage{data}, history...), "", "  ")
		return append(out, '\n'), e
	case "custom":
		src, e := os.ReadFile(path)
		if e != nil {
			return nil, errors.New("cannot read template")
		}
		t, e := template.New("release").Option("missingkey=error").Parse(string(src))
		if e != nil || t.Execute(&b, r) != nil {
			return nil, errors.New("invalid template or template execution failed")
		}
		if len(old) > 0 && !bytes.HasSuffix(b.Bytes(), []byte("\n")) {
			b.WriteByte('\n')
		}
	case "markdown":
		if len(old) == 0 {
			b.WriteString("# Changelog\n\n")
		} else {
			pos := heading.FindIndex(old)
			if pos != nil {
				b.Write(old[:pos[0]])
				old = old[pos[0]:]
			} else {
				b.Write(old)
				b.WriteString("\n\n")
				old = nil
			}
		}
		fmt.Fprintf(&b, "## [%s]\n", r.Version)
		for _, section := range []string{"Added", "Changed", "Fixed", "Removed", "Breaking", "Other"} {
			first := true
			for _, n := range r.Notes {
				if n.Section != section {
					continue
				}
				if first {
					fmt.Fprintf(&b, "\n### %s\n\n", section)
					first = false
				}
				fmt.Fprintf(&b, "- %s (%s)\n", n.Text, strings.Join(n.SHAs, ", "))
				if n.Migration != "" {
					fmt.Fprintf(&b, "  - %s\n", n.Migration)
				}
			}
		}
		if len(old) > 0 {
			b.WriteByte('\n')
		}
	default:
		return nil, errors.New("unknown format")
	}
	b.Write(old)
	return b.Bytes(), nil
}
