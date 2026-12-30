package parser

import (
	"regexp"
	"slices"
	"testing"

	"github.com/MelmGo/gitscribe/internal/git"
)

func TestParse(t *testing.T) {
	for _, tc := range []struct{ s, b, section, typ string }{
		{"FEAT: add", "", "Added", "feat"},
		{"Fix(ui): crash", "", "Fixed", "fix"},
		{"Docs: usage", "", "Changed", "docs"},
		{"FEAT!: api", "", "Breaking", "feat"},
		{"BuIlD: update", "", "Other", "other"},
		{"docſ: usage", "", "Other", "other"},
		{"ReVeRt: change", "", "Removed", "revert"},
		{"Fix: api", "BREAKING CHANGE: api", "Breaking", "fix"},
		{"build(toolchain)!: require Go 1.23", "", "Breaking", "other"},
		{"build: update", "", "Other", "other"},
		{"feat(ui): add", "", "Added", "feat"},
		{"fix: crash", "", "Fixed", "fix"},
		{"docs: a", "", "Changed", "docs"},
		{"test: b", "", "Changed", "test"},
		{"chore: c", "", "Changed", "chore"},
		{"refactor: d", "", "Changed", "refactor"},
		{"perf: e", "", "Changed", "perf"},
		{"remove: legacy", "", "Removed", "remove"},
		{"fix!: api", "", "Breaking", "fix"},
		{"feat(a)!: break", "", "Breaking", "feat"},
		{"oops", "details\nBREAKING CHANGE: api", "Breaking", "other"},
		{"random", "", "Other", "other"},
		{"Merge branch a", "", "", ""},
		{"chore: release v1", "", "", ""},
	} {
		t.Run(tc.s, func(t *testing.T) {
			got := Parse([]git.Commit{{Subject: tc.s, Body: tc.b}}, []*regexp.Regexp{regexp.MustCompile("^Merge"), regexp.MustCompile("^chore: release")})
			if tc.section == "" && len(got) == 0 {
				return
			}
			if len(got) != 1 || got[0].Section != tc.section || got[0].Type != tc.typ {
				t.Fatal(got)
			}
		})
	}
}

func TestBreakingVisibility(t *testing.T) {
	for _, tc := range []struct{ name, body, section string }{
		{"HTML comment", "<!--\nBREAKING CHANGE: example\n-->", "Changed"},
		{"pre", "<pre>\nBREAKING CHANGE: example\n</pre>", "Changed"},
		{"code", "<code>\nBREAKING CHANGE: example\n</code>", "Changed"},
		{"script", "<script>\nBREAKING CHANGE: example\n</script>", "Changed"},
		{"template", "<template>\nBREAKING CHANGE: example\n</template>", "Changed"},
		{"pre with attributes", "<PRE class=\"example\">\nBREAKING-CHANGE: example\n</PRE>", "Changed"},
		{"after pre", "<pre>\nBREAKING CHANGE: example\n</pre>\nBREAKING CHANGE: real", "Breaking"},
		{"backticks", "```text\nBREAKING CHANGE: example\n```", "Changed"},
		{"tildes", "~~~\nBREAKING-CHANGE: example\n~~~", "Changed"},
		{"after backticks", "```\nBREAKING-CHANGE: example\n```\nBREAKING CHANGE: real", "Breaking"},
		{"after tildes", "  ~~~text\r\nBREAKING CHANGE: example\r\n ~~~~ \r\nBREAKING-CHANGE: real", "Breaking"},
		{"unclosed", "````\n~~~\n```\n````text\nBREAKING CHANGE: example", "Changed"},
		{"empty footer", "~~~\n~~~\nBREAKING CHANGE:", "Breaking"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Parse([]git.Commit{{Subject: "docs: usage", Body: tc.body}}, nil)
			if len(got) != 1 || got[0].Section != tc.section {
				t.Fatalf("want %s, got %+v", tc.section, got)
			}
		})
	}
}

func TestBreakingFooterBeforeComment(t *testing.T) {
	if got, found := BreakingFooter("BREAKING CHANGE: remove v1 <!-- internal -->"); !found || got != "remove v1" {
		t.Fatalf("got %q, found %v", got, found)
	}
}

func TestBreakingFooterInlineCode(t *testing.T) {
	const description = "remove <code>v1</code> support"
	if got, ok := BreakingFooter("BREAKING CHANGE: " + description); !ok || got != description {
		t.Fatalf("got %q, %v", got, ok)
	}
}

func TestBreakingFooterCodeSpans(t *testing.T) {
	const example = "Example `\nBREAKING CHANGE: example\n`"
	for _, tc := range []struct{ name, body, section, description string }{
		{"example", example, "Changed", ""},
		{"after example", example + "\nBREAKING CHANGE: remove `v1`", "Breaking", "remove `v1`"},
		{"double backticks", "Example ``with `\nBREAKING-CHANGE: example\n``", "Changed", ""},
		{"unclosed", "Example `\nBREAKING CHANGE: real", "Breaking", "real"},
		{"before example", "BREAKING CHANGE: remove v1 `\nexample\n`", "Breaking", "remove v1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Parse([]git.Commit{{Subject: "docs: usage", Body: tc.body}}, nil)
			if len(got) != 1 || got[0].Section != tc.section {
				t.Fatalf("want %s, got %+v", tc.section, got)
			}
			if desc, found := BreakingFooter(tc.body); desc != tc.description || found != (tc.section == "Breaking") {
				t.Fatalf("got %q, found %v", desc, found)
			}
		})
	}
}

func TestBodyLinesCodeSpans(t *testing.T) {
	const migration = "Migration: set A"
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"inline span within code span", "`\n<span>\n" + migration + "\n</span>\n`", nil},
		{"hidden div interrupts paragraph", "Text `\n<div hidden> `\n" + migration + "\n</div>", []string{"Text `"}},
		{"comment interrupts paragraph", "Text `\n<!-- `\n" + migration + "\n-->", []string{"Text `"}},
		{"invalid fence in span", "Text `\n```a``\n" + migration + "\n`", nil},
		{"nonbreaking space in span", "Text `\n\u00a0\n" + migration + "\n`", nil},
		{"separate paragraphs", "Text `\n\n" + migration + "\n`", []string{"Text `", "", migration, "`"}},
		{"matching runs", "Use ``a `\r\n" + migration + "\r\nb`` here\r\n" + migration, []string{migration}},
		{"escaped opener", "\\`\n" + migration + "\n`", []string{"\\`", migration, "`"}},
		{"unmatched", "``\n" + migration + "\n`", []string{"``", migration, "`"}},
		{"inline", "Migration: use `v2`", []string{"Migration: use `v2`"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := slices.Collect(BodyLines(tc.body)); !slices.Equal(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBodyLinesHTMLBlocks(t *testing.T) {
	const hidden = "Migration: delete config.yaml"
	const visible = "Migration: rename settings.yaml"
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"visible table head", "<thead>\n" + visible + "\n</thead>", []string{"<thead>", visible, "</thead>"}},
		{"hidden row group", "<table><tbody hidden><tr><td>\n" + hidden + "\n</td></tr></tbody></table>", nil},
		{"hidden table head", "<table><thead hidden><tr><th>\n" + hidden + "\n</th></tr></thead></table>", nil},
		{"unclosed hidden row group", "<tbody hidden>\n" + hidden, nil},
		{"unclosed hidden table head", "<thead hidden>\n" + hidden, nil},
		{"mixed case hidden row group", "<TBODY class=sample HiDdEn>\n" + hidden + "\n</tbody>\n" + visible, []string{visible}},
		{"mixed case hidden table head", "<THEAD class=\"example\" HIDDEN>\n" + hidden + "\n</thead>\n" + visible, []string{visible}},
		{"hidden row group with omitted row and cell ends", "<tbody hidden><tr><td>\n" + hidden + "\n</tbody>\n" + visible, []string{visible}},
		{"hidden table head with omitted row and cell ends", "<thead hidden><tr><th>\n" + hidden + "\n</thead>\n" + visible, []string{visible}},
		{"hidden table with omitted row group end", "<table hidden><tbody><tr><td>\n" + hidden + "\n</table>\n" + visible, []string{visible}},
		{"hidden table with omitted table head end", "<table hidden><thead><tr><th>\n" + hidden + "\n</table>\n" + visible, []string{visible}},
		{"hidden table with omitted cell and row ends", "<table hidden><tr><td>\n" + hidden + "\n</table>\n" + visible, []string{visible}},
		{"hidden row with omitted cell end", "<table><tr hidden><td>\n" + hidden + "\n</tr></table>\n" + visible, []string{visible}},
		{"hidden table with omitted header cell and row ends", "<table hidden><tr><th>\n" + hidden + "\n</table>\n" + visible, []string{visible}},
		{"hidden row with omitted header cell end", "<table><tr hidden><th>\n" + hidden + "\n</tr></table>\n" + visible, []string{visible}},
		{"hidden table with omitted row end", "<table hidden><tr><td>\n" + hidden + "\n</td></table>\n" + visible, []string{visible}},
		{"hidden table", "<table hidden>\n" + hidden + "\n</table>", nil},
		{"mixed case table", "<TABLE class=\"example\" HIDDEN>\n" + hidden + "\n</TABLE>\n" + visible, []string{visible}},
		{"nested table", "<table hidden><table></table>\n" + hidden + "\n</table>\n" + visible, []string{visible}},
		{"unclosed table", visible + "\n<table hidden>\n" + hidden, []string{visible}},
		{"visible table", "<table>\n" + visible + "\n</table>", []string{"<table>", visible, "</table>"}},
		{"hidden ol", "<ol hidden>\n" + hidden + "\n</ol>", nil},
		{"mixed case ol", "<Ol class=x HiDdEn>\n" + hidden + "\n</oL>\n" + visible, []string{visible}},
		{"nested ol", "<ol hidden><ol></ol>\n" + hidden + "\n</ol>\n" + visible, []string{visible}},
		{"unclosed ol", visible + "\n<ol hidden>\n" + hidden, []string{visible}},
		{"visible ol", "<ol>\n" + visible + "\n</ol>", []string{"<ol>", visible, "</ol>"}},
		{"nested span", "<SpAn hidden><span></span>\n" + hidden + "\n</SPAN>\n" + visible, []string{visible}},
		{"visible span", "<span>\n" + visible + "\n</span>", []string{"<span>", visible, "</span>"}},
		{"hidden article", "<article hidden>\nMigration: Run cleanup\n</article>\n" + visible, []string{visible}},
		{"hidden aside", "<aside hidden>\nMigration: Run cleanup\n</aside>\n" + visible, []string{visible}},
		{"nested header", "<header hidden><header></header>\n" + hidden + "\n</header>\n" + visible, []string{visible}},
		{"hidden nav", "<nav hidden>\n" + hidden + "\n</nav>", nil},
		{"nested nav", "<nav hidden><nav></nav>\n" + hidden + "\n</nav>\n" + visible, []string{visible}},
		{"nested figure", "<figure hidden><figure></figure>\n" + hidden + "\n</figure>\n" + visible, []string{visible}},
		{"unclosed nav", visible + "\n<nav hidden>\n" + hidden, []string{visible}},
		{"mixed case nav with attributes", "<NaV class=x HiDdEn id=y>\n" + hidden + "\n</NAV>\n" + visible, []string{visible}},
		{"nested main", "<main hidden><main></main>\n" + hidden + "\n</main>\n" + visible, []string{visible}},
		{"nested article", "<ArTiClE class=x HiDdEn id=y><article></article>\nMigration: Run cleanup\n</ARTICLE>\n" + visible, []string{visible}},
		{"nested aside", "<AsIdE class=x HIDDEN id=y><aside></aside>\nMigration: Run cleanup\n</ASIDE>\n" + visible, []string{visible}},
		{"unclosed article", visible + "\n<article hidden>\nMigration: Run cleanup", []string{visible}},
		{"unclosed aside", visible + "\n<aside hidden>\nMigration: Run cleanup", []string{visible}},
		{"visible article", "<article>\n" + visible + "\n</article>", []string{"<article>", visible, "</article>"}},
		{"visible aside", "<aside>\n" + visible + "\n</aside>", []string{"<aside>", visible, "</aside>"}},
		{"hidden section", "<section hidden>\n" + hidden + "\n</section>\n" + visible, []string{visible}},
		{"uppercase hidden section", "<SECTION HIDDEN=\"hidden\">\n" + hidden + "\n</SECTION>", nil},
		{"nested section", "<section hidden><section></section>\n" + hidden + "\n</section>\n" + visible, []string{visible}},
		{"visible section", "<section>\n" + visible + "\n</section>", []string{"<section>", visible, "</section>"}},
		{"hidden div", "<div hidden>\n" + hidden + "\n</div>\n" + visible, []string{visible}},
		{"nested div", `<DIV title="a > b" HIDDEN="until-found" id=x><div></div>` + "\n" + hidden + "\n</DiV>\n" + visible, []string{visible}},
		{"unclosed hidden div", visible + "\n<div\n hidden>\n" + hidden, []string{visible}},
		{"visible path ending in hidden", "<div data-path=/docs/hidden>\n" + visible + "\n</div>", []string{"<div data-path=/docs/hidden>", visible, "</div>"}},
		{"visible div", `<div data-hidden data-example="<div hidden>" class="foo hidden bar" title=hidden>` + "\n" + visible + "\n</div>", []string{`<div data-hidden data-example="<div hidden>" class="foo hidden bar" title=hidden>`, visible, "</div>"}},
		{"code", "<code>\n" + hidden + "\n</code>", nil},
		{"code attributes", "<CODE class=\"example\">\n" + hidden + "\n</CoDe>\n" + visible, []string{visible}},
		{"code unclosed", visible + "\n<code>\n" + hidden, []string{visible}},
		{"inline code", "Migration: use <code>v2</code>", []string{"Migration: use <code>v2</code>"}},
		{"inline then block", "<code>x</code> <code>\n" + hidden + "\n</code>\n" + visible, []string{visible}},
		{"nested code", "<code><code>example</code>\n" + hidden + "\n</code>\n" + visible, []string{visible}},
		{"noframes", "<noframes>\n" + hidden + "\n</noframes>\n" + visible, []string{visible}},
		{"noframes mixed case", "<NoFrAmEs>\n" + hidden + "\n</nOfRaMeS>\n" + visible, []string{visible}},
		{"noframes attributes", "<noframes class=\"fallback\">\n" + hidden + "\n</noframes>", nil},
		{"noframes unclosed", visible + "\n<noframes>\n" + hidden, []string{visible}},
		{"xmp", "<xmp>\n" + hidden + "\n</xmp>\n" + visible, []string{visible}},
		{"xmp mixed case", "<XmP>\n" + hidden + "\n</xMp>\n" + visible, []string{visible}},
		{"xmp unclosed", visible + "\n<xmp>\n" + hidden, []string{visible}},
		{"iframe", "<iframe>\n" + hidden + "\n</iframe>\n" + visible, []string{visible}},
		{"iframe mixed case", "<iFrame>\n" + hidden + "\n</IFRAME>\n" + visible, []string{visible}},
		{"iframe attributes", "<iframe src=\"about:blank\">\n" + hidden + "\n</iframe>", nil},
		{"iframe unclosed", visible + "\n<iframe>\n" + hidden, []string{visible}},
		{"plain", "<style>\n" + hidden + "\n</style>\n" + visible, []string{visible}},
		{"attributes", "<STYLE media=\"screen\">\n" + hidden + "\n</StYle>\n" + visible, []string{visible}},
		{"unclosed", visible + "\n<style>\n" + hidden, []string{visible}},
		{"raw text", "<style>\n</script>\n</ſtyle>\n" + hidden + "\n</style>", nil},
		{"different tag", "<stylesheet>\n" + visible, []string{"<stylesheet>", visible}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := slices.Collect(BodyLines(tc.body)); !slices.Equal(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
