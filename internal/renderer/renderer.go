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
	"unicode/utf8"

	"github.com/MelmGo/gitscribe/internal/llm"
	"github.com/MelmGo/gitscribe/internal/parser"
	"gopkg.in/yaml.v3"
)

type Release struct {
	Version string          `json:"version"`
	Commits []parser.Change `json:"commits"`
	Notes   []llm.Note      `json:"notes"`
}

func Offline(version string, changes []parser.Change) Release {
	r := Release{version, changes, []llm.Note{}}
	for _, x := range changes {
		text := x.Text
		if x.Section == "Breaking" {
			description, _ := parser.BreakingFooter(x.Body)
			if description != "" &&
				!strings.EqualFold(strings.TrimSpace(text), description) &&
				!strings.EqualFold(strings.TrimSpace(x.Subject), description) {
				text += " — " + description
			}
		}
		r.Notes = append(r.Notes, llm.Note{Section: x.Section, Text: text, SHAs: []string{x.Short}})
	}
	return r
}

var yamlFrontMatter = regexp.MustCompile(`^---\r?\n((?:.*\n)*?)---\r?(?:\n|$)`)
var headingLine = regexp.MustCompile(`^ {0,3}##[ \t]`)

// A separator after a heading, list item, quote or thematic break is not a Setext underline.
var blockStart = regexp.MustCompile(`^ {0,3}(>|(#{1,6}|[-+*]|[0-9]{1,9}[.)])([ \t]|\r?$))`)
var thematicBreak = regexp.MustCompile(`^ {0,3}((-[ \t]*){3,}|(\*[ \t]*){3,}|(_[ \t]*){3,})\r?$`)
var setextTitle = regexp.MustCompile(`^ {0,3}[^ \t\r]`)
var setextUnderline = regexp.MustCompile(`^ {0,3}-+[ \t]*\r?$`)
var commentStart = regexp.MustCompile(`^ {0,3}<!--`)
var fenceLine = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")

func frontMatterEnd(src []byte) int {
	rest := bytes.TrimPrefix(src, []byte("\uFEFF"))
	if match := yamlFrontMatter.FindSubmatch(rest); match != nil {
		// A release heading and bullet list can also parse as a YAML sequence.
		var doc yaml.Node
		if yaml.Unmarshal(match[1], &doc) == nil && len(doc.Content) > 0 && doc.Content[0].Kind == yaml.MappingNode {
			return len(src) - len(rest) + len(match[0])
		}
	}
	return 0
}

func markdownInsertionPoint(src []byte, start int) int {
	var fence []byte
	fenceStart := -1
	commentOffset := -1
	rest := src[start:]
	if start == 0 {
		rest = bytes.TrimPrefix(src, []byte("\uFEFF"))
	}
	for len(rest) > 0 {
		line, next, _ := bytes.Cut(rest, []byte("\n"))
		offset := len(src) - len(rest)
		rest = next
		if commentOffset < 0 && fence == nil && commentStart.Match(line) {
			commentOffset = offset
			_, line, _ = bytes.Cut(line, []byte("<!--"))
		}
		if commentOffset >= 0 {
			for {
				_, tail, closed := bytes.Cut(line, []byte("-->"))
				if !closed {
					break
				}
				var opened bool
				_, line, opened = bytes.Cut(tail, []byte("<!--"))
				if !opened {
					commentOffset = -1
					break
				}
			}
			continue
		}
		if fence == nil && headingLine.Match(line) {
			return offset
		}
		match := fenceLine.FindSubmatch(line)
		if match == nil {
			if fence == nil && setextTitle.Match(line) {
				underline, _, _ := bytes.Cut(next, []byte("\n"))
				if setextUnderline.Match(underline) && !blockStart.Match(line) && !thematicBreak.Match(line) {
					return offset
				}
			}
			continue
		}
		marker, tail := match[1], match[2]
		if fence == nil {
			// Backtick fence info strings cannot contain backticks.
			if marker[0] != '`' || !bytes.ContainsRune(tail, '`') {
				fence = marker
				fenceStart = offset
			}
		} else if bytes.HasPrefix(marker, fence) && len(bytes.Trim(tail, " \t\r")) == 0 {
			fence = nil
			fenceStart = -1
		}
	}
	if commentOffset >= 0 {
		return commentOffset
	}
	return fenceStart
}

// Match complete attributes before hidden so quoted values cannot hide a visible container.
const hiddenContainer = `(?i:(?:div|section|article)[\s/]+(?:[^\s/=>]+(?:\s*=\s*(?:"[^"]*"|'[^']*'|[^\s"'>]+))?\s+)*hidden[\s/=>])`

var htmlOpener = regexp.MustCompile(`<(!--|` + hiddenContainer + `|(?i:script|style|template|textarea|title|iframe|xmp|noembed|noframes|details)(?:[\t\n\f\r />]|$))`)

func escapeHTMLOpeners(text string) string {
	var escaped strings.Builder
	for {
		match := htmlOpener.FindStringIndex(text)
		if match == nil {
			if escaped.Len() == 0 {
				return text
			}
			escaped.WriteString(text)
			return escaped.String()
		}
		escaped.WriteString(text[:match[0]])
		escaped.WriteString("&lt;")
		// Escaping a container exposes any openers inside its quoted attributes.
		text = text[match[0]+1:]
	}
}

func Render(r Release, format, path string, old []byte) ([]byte, error) {
	var b bytes.Buffer
	switch format {
	case "json":
		if !utf8.Valid(old) {
			return nil, errors.New("invalid UTF-8 in JSON history")
		}
		var history []json.RawMessage
		if len(old) > 0 && (json.Unmarshal(old, &history) != nil || history == nil) {
			return nil, errors.New("expected JSON release array")
		}
		for i, entry := range history {
			var fields map[string]json.RawMessage
			var version string
			if json.Unmarshal(entry, &fields) != nil || json.Unmarshal(fields["version"], &version) != nil || strings.TrimSpace(version) == "" {
				return nil, fmt.Errorf("expected JSON release with a nonempty string version at index %d", i)
			}
			for _, name := range []string{"commits", "notes"} {
				if value, ok := fields[name]; ok && value[0] != '[' {
					return nil, fmt.Errorf("expected %s to be an array in JSON release at index %d", name, i)
				}
			}
		}
		if r.Commits == nil {
			r.Commits = []parser.Change{}
		}
		if r.Notes == nil {
			r.Notes = []llm.Note{}
		}
		data, e := json.Marshal(r)
		if e != nil {
			return nil, e
		}
		out, e := json.MarshalIndent(append([]json.RawMessage{data}, history...), "", "  ")
		return append(out, '\n'), e
	case "custom":
		info, e := os.Stat(path)
		if e != nil {
			return nil, errors.New("cannot read template")
		}
		if !info.Mode().IsRegular() {
			return nil, errors.New("--template must point to a regular file")
		}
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
			end := frontMatterEnd(old)
			pos := markdownInsertionPoint(old, end)
			if end > 0 && (pos == end || end == len(old)) {
				b.Write(old[:end])
				if old[end-1] != '\n' {
					b.WriteByte('\n')
				}
				b.WriteByte('\n')
				old = old[end:]
			} else if pos >= 0 {
				b.Write(old[:pos])
				old = old[pos:]
			} else {
				b.Write(old)
				b.WriteString("\n\n")
				old = nil
			}
		}
		fmt.Fprintf(&b, "## [%s]\n", escapeHTMLOpeners(r.Version))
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
				fmt.Fprintf(&b, "- %s (%s)\n", escapeHTMLOpeners(n.Text), strings.Join(n.SHAs, ", "))
				if n.Migration != "" {
					fmt.Fprintf(&b, "  - %s\n", escapeHTMLOpeners(n.Migration))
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
