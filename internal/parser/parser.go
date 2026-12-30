package parser

import (
	"iter"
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

// HTML tag names use ASCII case folding. Go’s (?i) also matches ſ for s and K for k.
const scriptName = `[Ss][Cc][Rr][Ii][Pp][Tt]`
const styleName = `[Ss][Tt][Yy][Ll][Ee]`

const blockContainerName = `(?:(?i:div|article|main|nav|table|thead|tbody|tr|td|th|figure|header|footer|p|ul|ol|li)|[Bb][Ll][Oo][Cc][Kk][Qq][Uu][Oo][Tt][Ee]|[Ss][Ee][Cc][Tt][Ii][Oo][Nn]|[Aa][Ss][Ii][Dd][Ee])`
const containerName = `(?:` + blockContainerName + `|[Ss][Pp][Aa][Nn])`

var htmlBlockStart = regexp.MustCompile(`<!--|<(?:` + containerName + `|(?i:pre|code|template|textarea|title|iframe|xmp|noembed|noframes)|` + scriptName + `|` + styleName + `)([\s/>]|$)`)
var containerStart = regexp.MustCompile(`^<(` + containerName + `)(?:[\s/>]|$)`)

// Consume complete attributes so values such as class="hidden" don't hide a container.
var hiddenContainer = regexp.MustCompile(`^<` + containerName + `[\s/]+(?:[^\s/=>]+(?:\s*=\s*(?:"[^"]*"|'[^']*'|[^\s"'>]+))?\s+)*(?i:hidden)[\s/=>]`)

var isPreStart = regexp.MustCompile(`(?i)^<pre[\s/>]`)
var isCodeStart = regexp.MustCompile(`(?i)^<code[\s/>]`)
var isTemplateStart = regexp.MustCompile(`(?i)^<template[\s/>]`)
var isScriptStart = regexp.MustCompile(`^<` + scriptName + `[\s/>]`)
var isStyleStart = regexp.MustCompile(`^<` + styleName + `[\s/>]`)
var styleEnd = regexp.MustCompile(`</` + styleName + `\s*>`)
var scriptEnd = regexp.MustCompile(`</` + scriptName + `\s*>`)
var textElementStart = regexp.MustCompile(`(?i)^<(textarea|title|iframe|xmp|noembed|noframes)[\s/>]`)
var textElementEnds = map[string]*regexp.Regexp{
	"textarea": regexp.MustCompile(`(?i)</textarea\s*>`),
	"title":    regexp.MustCompile(`(?i)</title\s*>`),
	"iframe":   regexp.MustCompile(`(?i)</iframe\s*>`),
	"xmp":      regexp.MustCompile(`(?i)</xmp\s*>`),
	"noembed":  regexp.MustCompile(`(?i)</noembed\s*>`),
	"noframes": regexp.MustCompile(`(?i)</noframes\s*>`),
}
var blockToken = regexp.MustCompile(`<!--|</(?:` + containerName + `|(?i:pre|code|template))\s*>|(?i)<[a-z][a-z0-9:-]*(?:[\s/](?:[^"'>]|"[^"]*"|'[^']*')*)?>`)

// skipBlock consumes a comment, pre, code, template, textarea, title, iframe, xmp, noembed, noframes, script, style or hidden container block across line boundaries.
// Consume whole tags so quoted attributes cannot close the block.
func skipBlock(body string) (rest string, closed bool) {
	if strings.HasPrefix(body, "<!--") {
		_, rest, closed = strings.Cut(body[4:], "-->")
		return rest, closed
	}
	var stack []string
	for {
		match := blockToken.FindStringIndex(body)
		if match == nil || (len(stack) == 0 && match[0] != 0) {
			return "", false
		}
		token := body[match[0]:match[1]]
		body = body[match[1]:]
		var closing *regexp.Regexp
		container := containerStart.FindStringSubmatch(token)
		switch {
		case token == "<!--":
			_, body, _ = strings.Cut(body, "-->")
		case strings.HasPrefix(token, "</"):
			name := strings.TrimSpace(token[2 : len(token)-1])
			// List items, row groups, rows and cells may omit their end tags before the parent closes.
			child := ""
			switch strings.ToLower(name) {
			case "ul", "ol":
				child = "li"
			case "table", "thead", "tbody":
				child = "tr"
			case "tr":
				child = "td"
			}
			if child != "" {
				i := len(stack) - 1
				allowCells := child == "tr" || child == "td"
				allowGroups := strings.EqualFold(name, "table")
				for i > 0 && (stack[i] == child || (allowGroups && (stack[i] == "thead" || stack[i] == "tbody")) || (allowCells && (stack[i] == "td" || stack[i] == "th"))) {
					i--
				}
				if i >= 0 && strings.EqualFold(stack[i], name) {
					stack = stack[:i+1]
				}
			}
			if len(stack) == 0 || !strings.EqualFold(stack[len(stack)-1], name) {
				continue
			}
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				return body, true
			}
		case (len(stack) == 0 || stack[0] == "div" || stack[0] == "section" || stack[0] == "article" || stack[0] == "aside" || stack[0] == "main" || stack[0] == "nav" || stack[0] == "table" || stack[0] == "thead" || stack[0] == "tbody" || stack[0] == "tr" || stack[0] == "td" || stack[0] == "th" || stack[0] == "figure" || stack[0] == "blockquote" || stack[0] == "header" || stack[0] == "footer" || stack[0] == "p" || stack[0] == "ul" || stack[0] == "ol" || stack[0] == "li" || stack[0] == "span") && container != nil:
			// A paragraph can omit its end tag at the end of its parent.
			// It must not prevent an enclosing hidden container from closing.
			name := strings.ToLower(container[1])
			if name != "p" || len(stack) == 0 || stack[0] == "p" {
				stack = append(stack, name)
			}
		case isPreStart.MatchString(token):
			stack = append(stack, "pre")
		case isCodeStart.MatchString(token):
			stack = append(stack, "code")
		case isTemplateStart.MatchString(token):
			stack = append(stack, "template")
		case isScriptStart.MatchString(token):
			closing = scriptEnd
		case isStyleStart.MatchString(token):
			closing = styleEnd
		default:
			if m := textElementStart.FindStringSubmatch(token); m != nil {
				closing = textElementEnds[strings.ToLower(m[1])]
			}
		}
		if closing != nil {
			// Raw text ignores all tags except the matching closing tag.
			end := closing.FindStringIndex(body)
			if end == nil {
				return "", false
			}
			body = body[end[1]:]
			if len(stack) == 0 {
				return body, true
			}
		}
	}
}

var backticks = regexp.MustCompile("`+")
var htmlParagraphBreak = regexp.MustCompile(`^ {0,3}(?:<!--|<(?:` + blockContainerName + `|(?i:pre|textarea)|` + scriptName + `|` + styleName + `)(?:[ \t\r>]|$))`)

func opensFence(marker, tail string) bool {
	return marker[0] != '`' || !strings.Contains(tail, "`")
}

// A code span ends at a backtick run of exactly the opening length.
// An unmatched opener is literal and must not hide subsequent instructions.
func codeSpanEnd(body string, width int) int {
	offset := width
	for {
		line, _, more := strings.Cut(body[offset:], "\n")
		if offset != width {
			if strings.Trim(line, " \t\r") == "" || htmlParagraphBreak.MatchString(line) {
				return 0
			}
			if m := fenceLine.FindStringSubmatch(line); m != nil && opensFence(m[1], m[2]) {
				return 0
			}
		}
		for run := backticks.FindStringIndex(line); run != nil; run = backticks.FindStringIndex(line) {
			if run[1]-run[0] == width {
				return offset + run[1]
			}
			offset += run[1]
			line = line[run[1]:]
		}
		if !more {
			return 0
		}
		offset += len(line) + 1
	}
}

// BodyLines returns whole lines outside Markdown fences, multiline code spans,
// HTML comments and pre, code, template, textarea, title, iframe, xmp, noembed, noframes, script, style or hidden container blocks.
func BodyLines(body string) iter.Seq[string] {
	return bodyLines(body, false)
}

// Footer descriptions can stop at a multiline code span, HTML comment, pre, code, template, textarea, title, iframe, xmp, noembed, noframes, script, style or hidden container block. Migration evidence requires a whole line.
func bodyLines(body string, includePrefix bool) iter.Seq[string] {
	return func(yield func(string) bool) {
		rest := body
		var fence string

		for rest != "" {
			current := rest
			line, next, newline := strings.Cut(rest, "\n")
			rest = next
			if newline {
				line = strings.TrimSuffix(line, "\r")
			}
			if m := fenceLine.FindStringSubmatch(line); m != nil {
				marker, tail := m[1], m[2]
				if fence == "" {
					if opensFence(marker, tail) {
						fence = marker
					}
				} else if strings.HasPrefix(marker, fence) && strings.Trim(tail, " \t\r") == "" {
					fence = ""
					continue
				}
			}
			if fence != "" {
				continue
			}
			visible := true
			offset := 0
			for {
				match := htmlBlockStart.FindStringIndex(line[offset:])
				run := backticks.FindStringIndex(line[offset:])
				if run != nil && (match == nil || run[0] < match[0]) {
					start := offset + run[0]
					offset += run[1]
					// A backslash escapes only the first backtick in a run.
					prefix := line[:start]
					if (len(prefix)-len(strings.TrimRight(prefix, "\\")))%2 != 0 {
						offset = start + 1
						continue
					}
					end := codeSpanEnd(current[start:], offset-start)
					if end == 0 {
						continue
					}
					offset = start + end
					if offset > len(line) {
						if visible && includePrefix && !yield(line[:start]) {
							return
						}
						visible = false
						current = current[offset:]
						line, rest, _ = strings.Cut(current, "\n")
						offset = 0
					}
					continue
				}
				if match == nil {
					break
				}
				start := offset + match[0]
				if containerStart.MatchString(current[start:]) && !hiddenContainer.MatchString(current[start:]) {
					// Ignore markup inside quoted attributes of a visible container.
					if tag := blockToken.FindStringIndex(line[start:]); tag != nil && tag[0] == 0 {
						offset = start + tag[1]
						continue
					}
					offset += match[1]
					continue
				}
				after, closed := skipBlock(current[start:])
				// Preserve inline code in whole lines and footer descriptions.
				end := len(current) - len(after)
				if closed && end <= len(line) && isCodeStart.MatchString(line[start:]) {
					offset = end
					continue
				}
				if visible && includePrefix && !yield(line[:start]) {
					return
				}
				visible = false
				current = after
				offset = 0
				line, rest, _ = strings.Cut(current, "\n")
			}
			if visible && !yield(line) {
				return
			}
		}
	}
}

// BreakingFooter returns the first nonempty description and whether any
// breaking marker occurs outside fenced code, multiline code spans, comments and pre, code, template, textarea, title, iframe, xmp, noembed, noframes, script, style or hidden container blocks, even an empty one.
func BreakingFooter(body string) (string, bool) {
	found := false
	for line := range bodyLines(body, true) {
		if prefix := breaking.FindString(line); prefix != "" {
			found = true
			if description := strings.TrimSpace(line[len(prefix):]); description != "" {
				return description, true
			}
		}
	}
	return "", found
}
