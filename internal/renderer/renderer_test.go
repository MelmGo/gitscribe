package renderer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MelmGo/gitscribe/internal/llm"
	"github.com/MelmGo/gitscribe/internal/parser"
)

func TestRender(t *testing.T) {
	r := Offline("v2", []parser.Change{{Section: "Added", Text: "hello"}})
	old := "# Changelog\n\nIntro\n\n## [v1]\nold\n"
	b, e := Render(r, "markdown", "", []byte(old))
	if e != nil || string(b) != "# Changelog\n\nIntro\n\n## [v2]\n\n### Added\n\n- hello ()\n\n## [v1]\nold\n" {
		t.Fatal(string(b), e)
	}
	b, e = Render(r, "json", "", []byte(`[{"version":"v1"}]`))
	var history []Release
	if e != nil || json.Unmarshal(b, &history) != nil || len(history) != 2 || history[1].Version != "v1" || history[0].Commits[0].Text != "hello" {
		t.Fatal(string(b), e)
	}
	if _, e = Render(r, "json", "", []byte("bad")); e == nil {
		t.Fatal("accepted bad history")
	}
	path := filepath.Join(t.TempDir(), "tpl")
	for _, s := range []string{"{{.Version}}", "{{", "{{.Missing}}"} {
		if e = os.WriteFile(path, []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
		b, e = Render(r, "custom", path, []byte("old"))
		if strings.Contains(s, "Version") {
			if e != nil || string(b) != "v2\nold" {
				t.Fatal(string(b), e)
			}
		} else if e == nil {
			t.Fatal("bad template accepted")
		}
	}
}

func TestPreambleWithoutHeading(t *testing.T) {
	b, err := Render(Offline("v2", nil), "markdown", "", []byte("Project history"))
	if err != nil || string(b) != "Project history\n\n## [v2]\n" {
		t.Fatal(string(b), err)
	}
}

func TestMarkdownUnclosedComment(t *testing.T) {
	const preamble = "# Changelog\n\n"
	const draft = "<!-- draft\n## Example"
	got, err := Render(Offline("v2", nil), "markdown", "", []byte(preamble+draft))
	if want := preamble + "## [v2]\n\n" + draft; err != nil || string(got) != want {
		t.Fatalf("got %q, want %q, err %v", got, want, err)
	}
}

func TestMarkdownAdjacentComments(t *testing.T) {
	const preamble = "# Changelog\n\n<!-- первый --> <!-- второй\n## Example\n-->\n\n"
	const history = "## [1.0.0]\n- old"
	got, err := Render(Offline("1.1.0", nil), "markdown", "", []byte(preamble+history))
	if want := preamble + "## [1.1.0]\n\n" + history; err != nil || string(got) != want {
		t.Fatalf("got %q, want %q, err %v", got, want, err)
	}
}

func TestMarkdownPreamble(t *testing.T) {
	const setext = "[1.0.0]\r\n  ------- \r\n\r\n- Original note\r\n\r\n"
	const earlier = "[0.9.0]\n-------\n\n- Earlier note"
	const history = "## [1.0.0]\n\n- Original note\n"
	for _, tt := range []struct {
		name, example, history string
	}{
		{"unclosed backticks", "Intro", "```md\n## Example\ncode"},
		{"unclosed tildes after closed fence", "```\ncode\n```", "  ~~~\r\n## Example\r\n"},
		{"closed tildes without release", "~~~\n## Example\n~~~", ""},
		{"two Setext releases", "Intro", setext + earlier},
		{"Setext before ATX", "Intro", setext + "## [0.9.0]\n"},
		{"ATX before Setext", "Intro", history + "\n" + earlier},
		{"Setext in fence", "```md\nExample\n-------\n```", setext},
		{"Setext in comment", "<!--\nExample\n-------\n-->", setext},
		{"separator after list", "- Read the guide\n---", setext},
		{"separator after ordered list", "1. Read the guide\n---", history},
		{"separator after quote", "> Introduction\n---", setext},
		{"consecutive separators", "***\n---", history},
		{"separator after heading", "### Introduction\n---", setext},
		{"separator after blank line", "Intro\n\n---", setext},
		{"indented Setext example", "    Example\n    -------", setext},
		{"no indent", "Intro", history},
		{"one space", "Intro", " " + history},
		{"two spaces", "Intro", "  " + history},
		{"three spaces", "Intro", "   " + history},
		{"indented code", "    ## Example", history},
		{"indented heading in fence", "~~~\n   ## Example\n~~~", history},
		{"backticks", "```markdown\n## Example\n```", history},
		{"tildes", "~~~\n## Example\n~~~", history},
		{"HTML comment", "<!--\n## Example\n-->", history},
		{"HTML comment without previous release", "<!--\n## Example\n-->", ""},
		{"fence inside comment", "  <!--\n~~~\n## Example\n-->", history},
		{"comment opener inside fence", "~~~\n<!--\n~~~", history},
		{"single line comment", "<!-- Example -->", history},
		{"comments sharing a closing line", "<!-- first\n--> <!-- second --> <!-- third\n## Example\n-->", history},
		{"unclosed adjacent comment", "Intro", "<!-- first\n--> <!-- second\n## Example"},
		{"no previous release", "```\n## Example\n```", ""},
		{"long fence", "  ~~~~\r\n~~~\r\n```\r\n## Example\r\n  ~~~~~  ", history},
	} {
		t.Run(tt.name, func(t *testing.T) {
			preamble := "# Changelog\n\n" + tt.example + "\n\nEnd of intro."
			old := preamble
			want := preamble + "\n\n## [2.0.0]\n"
			if tt.history != "" {
				old += "\n\n" + tt.history
				want += "\n" + tt.history
			}
			got, err := Render(Offline("2.0.0", nil), "markdown", "", []byte(old))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

func TestMarkdownLeadingBOM(t *testing.T) {
	const bom = "\uFEFF"
	const first = "## [1.0.0]\n\n- Original note\n"
	for _, tt := range []struct {
		name, history string
	}{
		{"Setext at EOF", "   [1.0.0]\n---"},
		{"one release", first},
		{"multiple releases", first + "\n## [0.9.0]\n\n- Earlier note"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Render(Offline("2.0.0", nil), "markdown", "", []byte(bom+tt.history))
			if err != nil {
				t.Fatal(err)
			}
			want := bom + "## [2.0.0]\n\n" + tt.history
			if string(got) != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

func TestMarkdownHorizontalRules(t *testing.T) {
	const prefix = "---\n\n"
	const history = "## [1.0.0]\n\n- First release\n\n---\n\n## [0.9.0]\n"
	got, err := Render(Offline("1.1.0", nil), "markdown", "", []byte(prefix+history))
	if err != nil {
		t.Fatal(err)
	}
	if want := prefix + "## [1.1.0]\n\n" + history; string(got) != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestMarkdownFrontMatter(t *testing.T) {
	const yaml = "---\ntitle: Changelog\n---\n"
	const atx = "## [v1]\nold\n"
	for _, tt := range []struct {
		name, prefix, history string
	}{
		{"ATX", yaml, atx},
		{"Setext", yaml, "[v1]\n---\nold\n"},
		{"no releases with final newline", yaml, ""},
		{"no releases without final newline", strings.TrimSuffix(yaml, "\n"), ""},
		{"existing blank line", yaml + "\n", atx},
		{"heading in YAML", "\uFEFF---\r\n## Comment\r\ntitle: Changelog\r\n---\r\n", atx},
		{"unclosed delimiter", "---\nIntro\n\n", atx},
	} {
		t.Run(tt.name, func(t *testing.T) {
			old := []byte(tt.prefix + tt.history)
			prefix, history := tt.prefix, tt.history
			if !strings.HasSuffix(prefix, "\n\n") {
				prefix = strings.TrimSuffix(prefix, "\n") + "\n\n"
			}
			for _, version := range []string{"v2", "v3"} {
				got, err := Render(Offline(version, nil), "markdown", "", old)
				if err != nil {
					t.Fatal(err)
				}
				if history != "" {
					history = "\n" + history
				}
				history = "## [" + version + "]\n" + history
				if want := prefix + history; string(got) != want {
					t.Fatalf("got %q, want %q", got, want)
				}
				old = got
			}
		})
	}
}

func TestInvalidJSONHistory(t *testing.T) {
	for _, old := range []string{
		`[null]`, `[42]`, `["text"]`, `[[]]`, `[{}]`,
		`[{"version":123}]`, `[{"version":null}]`, `[{"version":""}]`,
		`[{"version":"  "}]`, `[{"Version":"v1"}]`,
		`[{"version":"v2"},null,{"version":"v1"}]`,
	} {
		t.Run(old, func(t *testing.T) {
			if _, err := Render(Release{Version: "v3"}, "json", "", []byte(old)); err == nil {
				t.Fatal("accepted invalid release history")
			}
		})
	}
}

func TestJSONHistoryArrayFields(t *testing.T) {
	for _, field := range []string{"commits", "notes"} {
		old := `[{"version":"v2"},{"version":"v1","` + field + `":null}]`
		_, err := Render(Release{Version: "v3"}, "json", "", []byte(old))
		if err == nil || !strings.Contains(err.Error(), field) || !strings.Contains(err.Error(), "index 1") {
			t.Fatalf("expected error identifying %s at index 1, got %v", field, err)
		}
	}
}

func TestJSONHistoryPreservesExtraFields(t *testing.T) {
	old := `[{"version":"Релиз 1","metadata":{"build":42}}]`
	data, err := Render(Release{Version: "v2"}, "json", "", []byte(old))
	if err != nil {
		t.Fatal(err)
	}
	data, err = Render(Release{Version: "v3"}, "json", "", data)
	if err != nil {
		t.Fatal(err)
	}
	var history []struct {
		Version  string
		Metadata map[string]int
	}
	if err := json.Unmarshal(data, &history); err != nil {
		t.Fatal(err)
	}
	if len(history) != 3 || history[0].Version != "v3" || history[1].Version != "v2" || history[2].Version != "Релиз 1" || history[2].Metadata["build"] != 42 {
		t.Fatal(string(data))
	}
}

func TestHTMLOpenersInReleaseNotes(t *testing.T) {
	const frames = `<iframe> <IFRAME> <iframe src="about:blank"> <iframe-example>`
	const escapedFrames = `&lt;iframe> &lt;IFRAME> &lt;iframe src="about:blank"> <iframe-example>`
	const xmpTags = `<xmp> <XMP> <xmp id="example"> <xmp-example>`
	const escapedXMPTags = `&lt;xmp> &lt;XMP> &lt;xmp id="example"> <xmp-example>`
	const noembeds = `<noembed> <NOEMBED> <noembed id="example"> <noembed-example>`
	const escapedNoembeds = `&lt;noembed> &lt;NOEMBED> &lt;noembed id="example"> <noembed-example>`
	const noFramesTags = `<noframes> <NOFRAMES> <noframes id="example"> <noframes-example>`
	const escapedNoFramesTags = `&lt;noframes> &lt;NOFRAMES> &lt;noframes id="example"> <noframes-example>`
	const divs = `<div hidden> <DIV class="example" HIDDEN> <div hidden="hidden"> <div title='a > b' hidden id=x> <div class="hidden"> <div class="a hidden b" data-hidden>`
	const escapedDivs = `&lt;div hidden> &lt;DIV class="example" HIDDEN> &lt;div hidden="hidden"> &lt;div title='a > b' hidden id=x> <div class="hidden"> <div class="a hidden b" data-hidden>`
	const sectionTags = `<section hidden> <SECTION HIDDEN> <section class="draft" hidden> <section class="hidden">`
	const escapedSectionTags = `&lt;section hidden> &lt;SECTION HIDDEN> &lt;section class="draft" hidden> <section class="hidden">`
	const articleTags = `<article hidden> <ARTICLE HIDDEN> <article id="example" hidden> <article> <article class="hidden">`
	const escapedArticleTags = `&lt;article hidden> &lt;ARTICLE HIDDEN> &lt;article id="example" hidden> <article> <article class="hidden">`
	const detailsTags = `<details> <DETAILS> <details class="example"> <details-example>`
	const escapedDetailsTags = `&lt;details> &lt;DETAILS> &lt;details class="example"> <details-example>`
	const history = "## [v1]\r\n<!-- preserved <article hidden> <section hidden> <style> <textarea> <template> <title> <iframe> <xmp> <noembed> <noframes> <details> -->\r\n- old"
	const titles = `<title> <TITLE> <title lang="ru"> <title-example>`
	const escapedTitles = `&lt;title> &lt;TITLE> &lt;title lang="ru"> <title-example>`
	const templates = `<template> <TEMPLATE> <Template id="example"> <template-example>`
	const escaped = `&lt;template> &lt;TEMPLATE> &lt;Template id="example"> <template-example>`
	const later = "\n### Other\n\n- visible (def)\n\n"
	path := filepath.Join(t.TempDir(), "tpl")
	if err := os.WriteFile(path, []byte("{{with index .Notes 0}}{{.Text}}|{{.Migration}}{{end}}"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		release Release
		want    string
	}{
		{"script at end of text", Offline("v2", []parser.Change{{Section: "Fixed", Text: "<script"}}),
			"### Fixed\n\n- &lt;script ()\n"},
		{"offline style", Offline("v2", []parser.Change{{Section: "Fixed", Text: "handle <style> <STYLE> <Style media=\"screen\">"}}),
			"### Fixed\n\n- handle &lt;style> &lt;STYLE> &lt;Style media=\"screen\"> ()\n"},
		{"llm style", Release{Version: "v2", Notes: []llm.Note{{Section: "Breaking", Text: "handle <STYLE> <style> <Style media=\"screen\">", Migration: "replace <Style media=\"screen\"> with <style-example>"}}},
			"### Breaking\n\n- handle &lt;STYLE> &lt;style> &lt;Style media=\"screen\"> ()\n  - replace &lt;Style media=\"screen\"> with <style-example>\n"},
		{"offline textarea", Offline("v2", []parser.Change{{Section: "Fixed", Text: "handle <textarea> and <textarea-example>"}}),
			"### Fixed\n\n- handle &lt;textarea> and <textarea-example> ()\n"},
		{"llm textarea", Release{Version: "v2", Notes: []llm.Note{{Section: "Breaking", Text: "<TEXTAREA>", Migration: `replace <textarea rows="3">`}}},
			"### Breaking\n\n- &lt;TEXTAREA> ()\n  - replace &lt;textarea rows=\"3\">\n"},
		{"offline title", Offline("v2", []parser.Change{{Section: "Fixed", Text: titles}}),
			"### Fixed\n\n- " + escapedTitles + " ()\n"},
		{"llm title", Release{Version: "v2", Notes: []llm.Note{{Section: "Breaking", Text: titles, Migration: "replace " + titles}}},
			"### Breaking\n\n- " + escapedTitles + " ()\n  - replace " + escapedTitles + "\n"},
		{"offline iframe", Offline("v2", []parser.Change{{Section: "Fixed", Text: frames}}),
			"### Fixed\n\n- " + escapedFrames + " ()\n"},
		{"llm iframe", Release{Version: "v2", Notes: []llm.Note{{Section: "Breaking", Text: frames, Migration: "replace " + frames}}},
			"### Breaking\n\n- " + escapedFrames + " ()\n  - replace " + escapedFrames + "\n"},
		{"offline xmp", Offline("v2", []parser.Change{{Section: "Fixed", Text: xmpTags}}),
			"### Fixed\n\n- " + escapedXMPTags + " ()\n"},
		{"llm xmp", Release{Version: "v2", Notes: []llm.Note{{Section: "Breaking", Text: xmpTags, Migration: "replace " + xmpTags}}},
			"### Breaking\n\n- " + escapedXMPTags + " ()\n  - replace " + escapedXMPTags + "\n"},
		{"offline noembed", Offline("v2", []parser.Change{{Section: "Fixed", Text: noembeds}}),
			"### Fixed\n\n- " + escapedNoembeds + " ()\n"},
		{"llm noembed", Release{Version: "v2", Notes: []llm.Note{{Section: "Breaking", Text: noembeds, Migration: "replace " + noembeds}}},
			"### Breaking\n\n- " + escapedNoembeds + " ()\n  - replace " + escapedNoembeds + "\n"},
		{"offline noframes", Offline("v2", []parser.Change{{Section: "Fixed", Text: noFramesTags}}),
			"### Fixed\n\n- " + escapedNoFramesTags + " ()\n"},
		{"llm noframes", Release{Version: "v2", Notes: []llm.Note{{Section: "Breaking", Text: noFramesTags, Migration: "replace " + noFramesTags}}},
			"### Breaking\n\n- " + escapedNoFramesTags + " ()\n  - replace " + escapedNoFramesTags + "\n"},
		{"offline divs", Offline("v2", []parser.Change{{Section: "Fixed", Text: divs}}), "### Fixed\n\n- " + escapedDivs + " ()\n"},
		{"offline sections", Offline("v2", []parser.Change{{Section: "Fixed", Text: sectionTags}}), "### Fixed\n\n- " + escapedSectionTags + " ()\n"},
		{"offline articles", Offline("v2", []parser.Change{{Section: "Fixed", Text: articleTags}}), "### Fixed\n\n- " + escapedArticleTags + " ()\n"},
		{"llm divs", Release{Version: "v2", Notes: []llm.Note{{Section: "Breaking", Text: divs, Migration: "replace " + divs}}},
			"### Breaking\n\n- " + escapedDivs + " ()\n  - replace " + escapedDivs + "\n"},
		{"llm sections", Release{Version: "v2", Notes: []llm.Note{{Section: "Breaking", Text: sectionTags, Migration: "replace " + sectionTags}}},
			"### Breaking\n\n- " + escapedSectionTags + " ()\n  - replace " + escapedSectionTags + "\n"},
		{"llm articles", Release{Version: "v2", Notes: []llm.Note{{Section: "Breaking", Text: articleTags, Migration: "replace " + articleTags}}},
			"### Breaking\n\n- " + escapedArticleTags + " ()\n  - replace " + escapedArticleTags + "\n"},
		{"offline details", Offline("v2", []parser.Change{{Section: "Fixed", Text: detailsTags}}),
			"### Fixed\n\n- " + escapedDetailsTags + " ()\n"},
		{"llm details", Release{Version: "v2", Notes: []llm.Note{{Section: "Breaking", Text: detailsTags, Migration: "replace " + detailsTags}}},
			"### Breaking\n\n- " + escapedDetailsTags + " ()\n  - replace " + escapedDetailsTags + "\n"},
		{"offline template", Offline("v2", []parser.Change{{Section: "Fixed", Text: templates}}),
			"### Fixed\n\n- " + escaped + " ()\n"},
		{"llm template", Release{Version: "v2", Notes: []llm.Note{{Section: "Breaking", Text: templates, Migration: "replace " + templates}}},
			"### Breaking\n\n- " + escaped + " ()\n  - replace " + escaped + "\n"},
		{"offline script", Offline("v2", []parser.Change{{Section: "Fixed", Text: "handle <script>"}}),
			"### Fixed\n\n- handle &lt;script> ()\n"},
		{"llm script", Release{Version: "v2", Notes: []llm.Note{{Section: "Breaking", Text: "handle <SCRIPT>", Migration: "replace <ScRiPt async> with <script-example>"}}},
			"### Breaking\n\n- handle &lt;SCRIPT> ()\n  - replace &lt;ScRiPt async> with <script-example>\n"},
		{"offline", Offline("v2", []parser.Change{{Section: "Fixed", Text: "<!-- скрытый текст"}}),
			"### Fixed\n\n- &lt;!-- скрытый текст ()\n"},
		{"llm", Release{Version: "v2", Notes: []llm.Note{{Section: "Breaking", SHAs: []string{"abc"}, Text: "one <!-- two <!--", Migration: "<!-- migrate"}}},
			"### Breaking\n\n- one &lt;!-- two &lt;!-- (abc)\n  - &lt;!-- migrate\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := tc.release
			r.Notes = append(r.Notes, llm.Note{Section: "Other", Text: "visible", SHAs: []string{"def"}})
			original := r.Notes[0]
			md, err := Render(r, "markdown", "", []byte(history))
			if err != nil || string(md) != "## [v2]\n\n"+tc.want+later+history {
				t.Errorf("markdown = %q, err = %v", md, err)
			}
			data, err := Render(r, "json", "", nil)
			var releases []Release
			if err != nil || json.Unmarshal(data, &releases) != nil || len(releases) != 1 || len(releases[0].Notes) != 2 ||
				releases[0].Notes[0].Text != original.Text || releases[0].Notes[0].Migration != original.Migration {
				t.Errorf("json = %s, err = %v", data, err)
			}
			custom, err := Render(r, "custom", path, nil)
			if err != nil || string(custom) != original.Text+"|"+original.Migration {
				t.Errorf("custom = %q, err = %v", custom, err)
			}
		})
	}
}

func TestHTMLOpenersInVersion(t *testing.T) {
	for _, tc := range []struct{ version, want string }{
		{"1.2.0<!--", "1.2.0&lt;!--"},
		{"1.2.0<textarea>", "1.2.0&lt;textarea>"},
		{"1.2.0<TEXTAREA>", "1.2.0&lt;TEXTAREA>"},
		{`1.2.0<textarea rows="3">`, `1.2.0&lt;textarea rows="3">`},
		{"1.2.0<iframe>", "1.2.0&lt;iframe>"},
		{"1.2.0<IFRAME>", "1.2.0&lt;IFRAME>"},
		{`1.2.0<iframe src="about:blank">`, `1.2.0&lt;iframe src="about:blank">`},
		{"1.2.0<iframe-example>", "1.2.0<iframe-example>"},
		{"1.2.0<xmp>", "1.2.0&lt;xmp>"},
		{"1.2.0<XMP>", "1.2.0&lt;XMP>"},
		{`1.2.0<xmp id="example">`, `1.2.0&lt;xmp id="example">`},
		{"1.2.0<xmp-example>", "1.2.0<xmp-example>"},
		{"1.2.0<noembed>", "1.2.0&lt;noembed>"},
		{"1.2.0<NOEMBED>", "1.2.0&lt;NOEMBED>"},
		{`1.2.0<noembed id="example">`, `1.2.0&lt;noembed id="example">`},
		{"1.2.0<noembed-example>", "1.2.0<noembed-example>"},
		{"1.2.0<noframes>", "1.2.0&lt;noframes>"},
		{"1.2.0<NOFRAMES>", "1.2.0&lt;NOFRAMES>"},
		{`1.2.0<noframes id="example">`, `1.2.0&lt;noframes id="example">`},
		{"1.2.0<noframes-example>", "1.2.0<noframes-example>"},
		{`1.2.0<div hidden>`, `1.2.0&lt;div hidden>`},
		{`1.2.0<DIV class="example" HIDDEN>`, `1.2.0&lt;DIV class="example" HIDDEN>`},
		{`1.2.0<div hidden="hidden">`, `1.2.0&lt;div hidden="hidden">`},
		{`1.2.0<div title='a > b' hidden id=x>`, `1.2.0&lt;div title='a > b' hidden id=x>`},
		{`1.2.0<div class="hidden">`, `1.2.0<div class="hidden">`},
		{`1.2.0<div class="a hidden b" data-hidden>`, `1.2.0<div class="a hidden b" data-hidden>`},
		{`1.2.0<div title="<style> <div hidden>" hidden>`, `1.2.0&lt;div title="&lt;style> &lt;div hidden>" hidden>`},
		{`1.2.0<section hidden>`, `1.2.0&lt;section hidden>`},
		{`1.2.0<SECTION HIDDEN>`, `1.2.0&lt;SECTION HIDDEN>`},
		{`1.2.0<section class="draft" hidden>`, `1.2.0&lt;section class="draft" hidden>`},
		{`1.2.0<section class="hidden">`, `1.2.0<section class="hidden">`},
		{`1.2.0<article hidden>`, `1.2.0&lt;article hidden>`},
		{`1.2.0<ARTICLE HIDDEN>`, `1.2.0&lt;ARTICLE HIDDEN>`},
		{`1.2.0<article id="example" hidden>`, `1.2.0&lt;article id="example" hidden>`},
		{"1.2.0<article>", "1.2.0<article>"},
		{`1.2.0<article class="hidden">`, `1.2.0<article class="hidden">`},
		{"1.2.0<details>", "1.2.0&lt;details>"},
		{"1.2.0<DETAILS>", "1.2.0&lt;DETAILS>"},
		{`1.2.0<details class="example">`, `1.2.0&lt;details class="example">`},
		{"1.2.0<details-example>", "1.2.0<details-example>"},
		{"1.2.0<title>", "1.2.0&lt;title>"},
		{"1.2.0<TITLE>", "1.2.0&lt;TITLE>"},
		{`1.2.0<title lang="ru">`, `1.2.0&lt;title lang="ru">`},
		{"1.2.0<template>", "1.2.0&lt;template>"},
		{"1.2.0<TEMPLATE>", "1.2.0&lt;TEMPLATE>"},
		{`1.2.0<Template id="example">`, `1.2.0&lt;Template id="example">`},
		{"1.2.0<template-example>", "1.2.0<template-example>"},
		{"1.2.0<style>", "1.2.0&lt;style>"},
		{"1.2.0<STYLE>", "1.2.0&lt;STYLE>"},
		{`1.2.0<Style media="screen">`, `1.2.0&lt;Style media="screen">`},
	} {
		t.Run(tc.version, func(t *testing.T) {
			version := tc.version
			const history = "## [1.1.0]\r\n<!-- preserved -->\r\n- old"
			r := Release{Version: version, Notes: []llm.Note{{Section: "Added", Text: "new", SHAs: []string{"abc"}}}}
			md, err := Render(r, "markdown", "", []byte("# Changelog\n\n"+history))
			want := "# Changelog\n\n## [" + tc.want + "]\n\n### Added\n\n- new (abc)\n\n" + history
			if err != nil || string(md) != want {
				t.Errorf("markdown = %q, err = %v", md, err)
			}
			data, err := Render(r, "json", "", nil)
			var releases []Release
			if err != nil || json.Unmarshal(data, &releases) != nil || len(releases) != 1 || releases[0].Version != version {
				t.Errorf("json = %s, err = %v", data, err)
			}
			path := filepath.Join(t.TempDir(), "tpl")
			if err := os.WriteFile(path, []byte("{{.Version}}"), 0600); err != nil {
				t.Fatal(err)
			}
			custom, err := Render(r, "custom", path, nil)
			if err != nil || string(custom) != version {
				t.Errorf("custom = %q, err = %v", custom, err)
			}
		})
	}
}

func TestOfflineBreakingDescription(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{"details\nBREAKING-CHANGE: remove /v1 endpoint  \r\nMore details", "update API — remove /v1 endpoint"},
		{"BREAKING CHANGE: update API", "update API"},
		{"<pre>\nBREAKING CHANGE: example\n</pre>\nBREAKING CHANGE: remove /v1 endpoint <!-- internal -->", "update API — remove /v1 endpoint"},
		{"BREAKING CHANGE: feat: update API", "update API"},
		{"BREAKING CHANGE:  \nBREAKING-CHANGE: remove /v1 endpoint", "update API — remove /v1 endpoint"},
		{"BREAKING CHANGE:  \nMore details", "update API"},
		{"", "update API"},
	} {
		change := parser.Change{Section: "Breaking", Text: "update API"}
		change.Subject = "feat: update API"
		change.Body = tc.body
		note := Offline("v2", []parser.Change{change}).Notes[0]
		if note.Text != tc.want || note.Migration != "" {
			t.Errorf("body %q: got %+v, want %q without migration", tc.body, note, tc.want)
		}
	}
}

func TestEmptyJSONHistoryArray(t *testing.T) {
	data, err := Render(Release{Version: "v1"}, "json", "", []byte("[]"))
	if err != nil {
		t.Fatal(err)
	}
	var history []Release
	if err := json.Unmarshal(data, &history); err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 || history[0].Version != "v1" {
		t.Fatal(string(data))
	}
}
