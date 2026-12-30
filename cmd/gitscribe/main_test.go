package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/MelmGo/gitscribe/internal/git"
)

func repository(t *testing.T) (string, func(...string) string) {
	t.Helper()
	dir := t.TempDir()
	command := func(args ...string) string {
		t.Helper()
		b, e := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if e != nil {
			t.Fatal(e, string(b))
		}
		return strings.TrimSpace(string(b))
	}
	command("init", "-b", "main")
	command("config", "user.name", "Test Author")
	command("config", "user.email", "test@example.invalid")
	command("config", "commit.gpgsign", "false")
	command("commit", "--allow-empty", "-m", "feat: first", "-m", "details")
	return dir, command
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if e := os.WriteFile(path, []byte(data), 0600); e != nil {
		t.Fatal(e)
	}
}

func TestGitRanges(t *testing.T) {
	dir, g := repository(t)
	history := func(from, to string) []git.Commit {
		t.Helper()
		cs, e := git.Local(dir).History(context.Background(), from, to, true)
		if e != nil {
			t.Fatal(e)
		}
		return cs
	}
	first := history("", "HEAD")
	if len(first) != 1 || first[0].Author != "Test Author" || first[0].Date == "" || first[0].Body != "details\n" || !strings.HasPrefix(first[0].SHA, first[0].Short) {
		t.Fatal(first)
	}
	g("tag", "v1")
	g("branch", "start")
	if e := os.Mkdir(filepath.Join(dir, "nested"), 0700); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"go.sum", "nested/package-lock.json", "nested/yarn.lock", "pnpm-lock.yaml"} {
		write(t, filepath.Join(dir, name), "excluded")
	}
	write(t, filepath.Join(dir, "z.txt"), strings.Repeat("visible", 3000))
	g("add", ".")
	g("commit", "-m", "fix: second")
	sha := g("rev-parse", "HEAD")
	for _, pair := range [][2]string{{"", "HEAD"}, {"v1", "main"}, {"start", sha}, {first[0].SHA, "HEAD"}} {
		cs := history(pair[0], pair[1])
		if len(cs) != 1 || cs[0].SHA != sha || strings.Contains(cs[0].Diff, "excluded") || !strings.Contains(cs[0].Diff, "visible") || len(cs[0].Diff) != git.DiffLimit {
			t.Fatalf("bad range or patch %v", pair)
		}
	}
	if len(history("", "v1")) != 0 {
		t.Fatal("unexpected commits")
	}
}

func TestGenerateWithAutomaticTagNamedHEAD(t *testing.T) {
	dir, g := repository(t)
	g("tag", "HEAD")
	g("commit", "--allow-empty", "-m", "fix: second")

	var out bytes.Buffer
	if err := run([]string{"generate", "--repo", dir, "--dry-run"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if md := out.String(); !strings.Contains(md, "second") || strings.Contains(md, "first") {
		t.Fatalf("expected only the second commit, got %q", md)
	}
}

func TestAutomaticTagWithReusedName(t *testing.T) {
	dir, g := repository(t)
	g("commit", "--allow-empty", "-m", "feat: release")
	g("tag", "-a", "v1", "-m", "release")
	g("tag", "z-stable", "v1")
	g("tag", "-f", "v1", "HEAD^")
	g("commit", "--allow-empty", "-m", "fix: latest")

	commits, err := git.Local(dir).History(context.Background(), "", "HEAD", false)
	if err != nil || len(commits) != 1 || commits[0].Subject != "fix: latest" {
		t.Fatalf("unexpected history %v, error %v", commits, err)
	}
}

func TestGenerateWithRenamedAnnotatedTag(t *testing.T) {
	dir, g := repository(t)
	g("tag", "-a", "v1", "-m", "release")
	g("tag", "stable", "v1")
	g("tag", "-d", "v1")
	g("commit", "--allow-empty", "-m", "fix: second")

	var out bytes.Buffer
	if err := run([]string{"generate", "--repo", dir, "--dry-run"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if md := out.String(); !strings.Contains(md, "second") || strings.Contains(md, "first") {
		t.Fatalf("expected only the second commit, got %q", md)
	}
}

func TestShortSHAWithAbbrevDisabled(t *testing.T) {
	dir, g := repository(t)
	g("config", "core.abbrev", "no")
	sha := g("rev-parse", "HEAD")
	generate := func(format string) string {
		t.Helper()
		var out bytes.Buffer
		args := []string{"generate", "--repo", dir, "--format", format, "--dry-run"}
		if err := run(args, &out, io.Discard); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}

	var releases []struct {
		Commits []git.Commit `json:"commits"`
	}
	if err := json.Unmarshal([]byte(generate("json")), &releases); err != nil {
		t.Fatal(err)
	}
	if len(releases) != 1 || len(releases[0].Commits) != 1 {
		t.Fatalf("unexpected releases: %+v", releases)
	}
	c := releases[0].Commits[0]
	if c.SHA != sha || c.Short == "" || len(c.Short) >= len(sha) || !strings.HasPrefix(sha, c.Short) {
		t.Fatalf("expected full and abbreviated hashes for %s, got %q and %q", sha, c.SHA, c.Short)
	}
	if md := generate("markdown"); !strings.Contains(md, "("+c.Short+")") {
		t.Fatalf("missing short SHA in Markdown: %s", md)
	}
	if got := g("config", "--local", "--get", "core.abbrev"); got != "no" {
		t.Fatalf("core.abbrev changed to %q", got)
	}
}

func TestCLI(t *testing.T) {
	dir, g := repository(t)
	output := filepath.Join(dir, "CHANGELOG.md")
	args := []string{"generate", "--repo", dir, "--output", output}
	var out, warn bytes.Buffer
	invoke := func(extra ...string) string {
		t.Helper()
		out.Reset()
		warn.Reset()
		if e := run(append(args, extra...), &out, &warn); e != nil {
			t.Fatal(e)
		}
		return out.String()
	}
	first := invoke("--dry-run")
	if _, e := os.Stat(output); !os.IsNotExist(e) || !strings.Contains(first, "first") {
		t.Fatal(first)
	}
	invoke()
	g("tag", "v1")
	g("commit", "--allow-empty", "-m", "fix: second")
	invoke("--release-version", "v2")
	b, e := os.ReadFile(output)
	if e != nil || strings.Count(string(b), "# Changelog") != 1 || !strings.HasSuffix(string(b), strings.TrimPrefix(first, "# Changelog\n\n")) || !strings.Contains(string(b), "## [v2]\n\n### Fixed\n\n- second") {
		t.Fatal(string(b), e)
	}
	if run(append(args, "--format=json"), &out, &warn) == nil {
		t.Fatal("overwrote invalid JSON")
	}
	after, _ := os.ReadFile(output)
	if !bytes.Equal(b, after) {
		t.Fatal("history changed")
	}
}

func TestSecurityAndFallback(t *testing.T) {
	dir, g := repository(t)
	g("commit", "--allow-empty", "-m", "fix: second", "-m", strings.Repeat("a", 17000))
	g("commit", "--allow-empty", "-m", "fix: third", "-m", strings.Repeat("b", 17000))
	var calls atomic.Int32
	key := strings.Repeat("Z", 32)
	t.Setenv("GITSCRIBE_LLM_API_KEY", key)
	t.Setenv("GITSCRIBE_AI", "true")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("missing credential")
		}
		content := `{"items":[{"ids":[0],"text":"AI rewrite"}]}`
		switch calls.Add(1) {
		case 2:
			content = "invalid"
		case 4:
			content = fmt.Sprintf(`{"items":[{"ids":[0],"text":"%s"}]}`, strings.Repeat(`\u005a`, 32))
		case 3:
			content = fmt.Sprintf(`{"items":[{"ids":[0],"text":"%s"}]}`, key)
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}}}})
	}))
	defer srv.Close()
	write(t, filepath.Join(dir, ".gitscribe.yaml"), "ai: true\nllm_base_url: "+srv.URL)
	args := []string{"generate", "--repo", dir, "--dry-run"}
	var out, warn bytes.Buffer
	if e := run(append(args, "--ai=false"), &out, &warn); e != nil {
		t.Fatal(e)
	}
	offline := out.String()
	if !strings.Contains(offline, "first") || !strings.Contains(offline, "second") || !strings.Contains(offline, "third") {
		t.Fatal(offline)
	}
	if calls.Load() != 0 {
		t.Fatal("unauthorized request")
	}
	for _, want := range []int32{2, 3, 4} {
		out.Reset()
		warn.Reset()
		e := run(append(args, "--ai", "--llm-base-url", srv.URL), &out, &warn)
		if e != nil || out.String() != offline || !strings.Contains(warn.String(), "warning") || strings.Contains(warn.String()+out.String(), key) || calls.Load() != want {
			t.Fatal("fallback or credential handling failed", e, calls.Load())
		}
	}
}

// Keep developer and CI settings out of tests, particularly real AI endpoints.
func TestMain(m *testing.M) {
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(strings.ToUpper(name), "GITSCRIBE_") {
			os.Unsetenv(name)
		}
	}
	os.Exit(m.Run())
}

func TestGenerateHelp(t *testing.T) {
	var out, help bytes.Buffer
	if err := run([]string{"generate", "--help"}, &out, &help); err != nil || !strings.Contains(help.String(), "Usage: gitscribe generate [flags]") || !strings.Contains(help.String(), "-dry-run") {
		t.Fatal(err, help.String())
	}
}

func TestRepositoryAI(t *testing.T) {
	dir, gitCommand := repository(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Values("Authorization") != nil {
			t.Error("unexpected Authorization")
		}
		switch r.URL.Path {
		case "/v1/chat/completions":
			fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"items\":[{\"ids\":[0],\"text\":\"Local rewrite\"}]}"}}]}`)
		case "/redirect/v1/chat/completions":
			http.Redirect(w, r, "/unexpected", http.StatusTemporaryRedirect)
		default:
			t.Error("unexpected request", r.URL.Path)
		}
	}))
	defer srv.Close()
	path := filepath.Join(dir, ".gitscribe.yaml")
	args := []string{"generate", "--repo", dir, "--dry-run"}
	var out, warn bytes.Buffer
	write(t, path, "ai: true\nllm_base_url: "+srv.URL)
	for _, tc := range []struct {
		key   string
		extra []string
	}{{}, {"inherited-secret", nil}, {"inherited-secret", []string{"--ai"}}} {
		t.Setenv("GITSCRIBE_LLM_API_KEY", tc.key)
		out.Reset()
		if err := run(append(args, tc.extra...), &out, &warn); err != nil || !strings.Contains(out.String(), "Local rewrite") || warn.Len() != 0 {
			t.Fatal(err, out.String(), warn.String())
		}
	}
	write(t, path, "ai: true\nllm_base_url: "+srv.URL+"/redirect")
	if err := run(args, &out, &warn); err != nil || calls.Load() != 4 || !strings.Contains(warn.String(), "warning") {
		t.Fatal(err, calls.Load(), warn.String())
	}
	// A credential in commit metadata must also stay out of the request body.
	gitCommand("commit", "--allow-empty", "-m", "fix: cleanup", "-m", "inherited-secret and synthetic&secret")
	write(t, path, "ai: true\nllm_base_url: "+srv.URL)
	for _, key := range []string{"inherited-secret", "synthetic&secret"} {
		t.Setenv("GITSCRIBE_LLM_API_KEY", key)
		out.Reset()
		warn.Reset()
		if err := run(args, &out, &warn); err != nil || calls.Load() != 4 ||
			!strings.Contains(warn.String(), "warning") || !strings.Contains(out.String(), "cleanup") {
			t.Fatal(err, calls.Load(), out.String(), warn.String())
		}
	}
}

type forbiddenTransport struct{ t *testing.T }

func (f forbiddenTransport) RoundTrip(*http.Request) (*http.Response, error) {
	f.t.Error("unexpected external request")
	return nil, fmt.Errorf("unexpected request")
}

func TestRepositoryCannotEnableRemoteAI(t *testing.T) {
	old := http.DefaultTransport
	http.DefaultTransport = forbiddenTransport{t}
	defer func() { http.DefaultTransport = old }()
	dir, _ := repository(t)
	for _, setting := range []string{"", "llm_base_url: https://localhost.example.org", "llm_base_url: http://127.0.0.1.example.org"} {
		write(t, filepath.Join(dir, ".gitscribe.yaml"), "ai: true\n"+setting)
		if err := run([]string{"generate", "--repo", dir, "--dry-run"}, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
			t.Fatal("accepted remote AI", setting)
		}
	}
}

func TestTerraformLocksExcludedBeforeDiffLimit(t *testing.T) {
	dir, g := repository(t)
	if err := os.Mkdir(filepath.Join(dir, "infra"), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, ".terraform.lock.hcl"), strings.Repeat("root-lock\n", 1000))
	write(t, filepath.Join(dir, "infra", ".terraform.lock.hcl"), strings.Repeat("nested-lock\n", 1000))
	write(t, filepath.Join(dir, "infra", "main.tf"), "locals { enabled = true }\n"+strings.Repeat("# padding\n", 1000))
	g("add", "-f", ".")
	g("commit", "-m", "feat: add infrastructure")

	commits, err := git.Local(dir).History(context.Background(), "HEAD^", "HEAD", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 {
		t.Fatalf("got %d commits, want 1", len(commits))
	}
	diff := commits[0].Diff
	for _, excluded := range []string{".terraform.lock.hcl", "root-lock", "nested-lock"} {
		if strings.Contains(diff, excluded) {
			t.Errorf("diff contains %q", excluded)
		}
	}
	if !strings.Contains(diff, "infra/main.tf") || !strings.Contains(diff, "+locals { enabled = true }") {
		t.Error("missing Terraform configuration change")
	}
	if len(diff) != 8192 {
		t.Errorf("got %d diff bytes, want 8192", len(diff))
	}
}

func TestDiffFromSubdirectoryExcludesRepositoryLocks(t *testing.T) {
	dir, g := repository(t)
	for _, name := range []string{"internal", "frontend"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(dir, "go.sum"), strings.Repeat("root-lock\n", 1000))
	write(t, filepath.Join(dir, "frontend", "package-lock.json"), "sibling-lock\n")
	write(t, filepath.Join(dir, "main.go"), "package main\n"+strings.Repeat("// padding\n", 1000))
	g("add", "-f", ".")
	g("commit", "-m", "feat: add source and dependencies")

	for _, relative := range []string{"false", "true"} {
		g("config", "diff.relative", relative)
		t.Run("diff.relative="+relative, func(t *testing.T) {
			commits, err := git.Local(filepath.Join(dir, "internal")).History(context.Background(), "HEAD^", "HEAD", true)
			if err != nil {
				t.Fatal(err)
			}
			if len(commits) != 1 {
				t.Fatalf("got %d commits, want 1", len(commits))
			}
			diff := commits[0].Diff
			for _, excluded := range []string{"go.sum", "package-lock.json", "root-lock", "sibling-lock"} {
				if strings.Contains(diff, excluded) {
					t.Errorf("diff contains %q", excluded)
				}
			}
			if !strings.Contains(diff, "main.go") || !strings.Contains(diff, "+package main") {
				t.Error("missing source change")
			}
			if len(diff) != git.DiffLimit {
				t.Errorf("got %d diff bytes, want %d", len(diff), git.DiffLimit)
			}
		})
	}
}

func TestMigrationNotes(t *testing.T) {
	const body = `<TeMpLaTe id="example">
<template></template>
Migration: delete old data
</TEMPLATE>
Migration: keep old data
` + "~~~sql\nMigration: drop old table\n~~~\n<!--\nMigration: remove legacy.yaml\n-->\n<pre>\nMigration: remove index\n</pre>\n<SCRIPT type=\"text/javascript\">\nMigration: reset database\n</script>\nMigration: dbmate up\nMigration: goose up\nMigration: sqitch deploy\nMigration: use la API nueva\n<style>\nMigration: delete config.yaml\n</style>\n<STYLE media=\"screen\">\nMigration: delete config.yaml\n</style>\nMigration: rename settings.yaml\n<style>\nMigration: delete config.yaml"
	check := migrationChecker(t, body)
	for _, tc := range []struct {
		name, text, migration string
		fallback              bool
	}{
		{"invented", "Migración: elimine la configuración anterior", "", true},
		{"Rails chain", "rails db:drop && rails db:prepare", "", true},
		{"command after HTML break", "Updated API<br>rails db:drop", "", true},
		{"description after HTML break", "Updated API<br>Fixed a crash in rails db:drop", "", false},
		{"dbmate chain", "dbmate down; dbmate up", "", true},
		{"shell prompt", "$ npx prisma db push", "", true},
		{"quoted command", "> alembic upgrade head", "", true},
		{"bullet command", "- npx prisma db push", "", true},
		{"numbered command", "1. `alembic upgrade head`", "", true},
		{"bullet fix", "- Fixed a crash in dbmate up", "", false},
		{"database fix", "Fixed database migration rollback", "", false},
		{"encoded marker", "Migr&#97;tion: delete all data", "", true},
		{"nonbreaking space", "Migration\u00a0: delete config.yaml", "", true},
		{"narrow nonbreaking space", "Migration\u202f: delete config.yaml", "", true},
		{"encoded nonbreaking space", "Migration&nbsp;: delete config.yaml", "", true},
		{"ordinary entity", "Fixed A &amp; B", "", false},
		{"description", "Se actualizó la API", "", false},
		{"code example", "Se actualizó la API", "Migration: drop old table", true},
		{"HTML comment", "Se actualizó la API", "Migration: remove legacy.yaml", true},
		{"HTML example", "Se actualizó la API", "Migration: remove index", true},
		{"HTML script", "Updated API", "Migration: reset database", true},
		{"nested template", "Updated API", "Migration: delete old data", true},
		{"confirmed after template", "Updated API", "Migration: keep old data", false},
		{"HTML style", "Updated API", "Migration: delete config.yaml", true},
		{"confirmed after style", "Updated API", "Migration: rename settings.yaml", false},
		{"confirmed sqitch", "Updated API", "Migration: sqitch deploy", false},
		{"confirmed goose", "Updated API", "Migration: goose up", false},
		{"confirmed dbmate after script", "Updated API", "Migration: dbmate up", false},
		{"confirmed", "Se actualizó la API", "Migration: use la API nueva", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check(t, tc.text, tc.migration, tc.fallback)
		})
	}
	t.Run("unclosed template", func(t *testing.T) {
		migrationChecker(t, "<template>\nMigration: delete old data")(t, "Updated API", "Migration: delete old data", true)
	})
}

func TestMarkdownCodeSpanMigrationEvidence(t *testing.T) {
	const migration = "Migration: run alembic upgrade head"
	const example = "Example: `\n" + migration + "\n`"
	t.Run("example only", func(t *testing.T) {
		migrationChecker(t, example)(t, "Updated API", migration, true)
	})
	t.Run("confirmed after example", func(t *testing.T) {
		migrationChecker(t, example+"\n"+migration)(t, "Updated API", migration, false)
	})
}

func TestHiddenArticleMigrationEvidence(t *testing.T) {
	const migration = "Migration: Run cleanup"
	for _, tc := range []struct {
		name, body string
		fallback   bool
	}{
		{"hidden", "<article hidden>\n" + migration + "\n</article>", true},
		{"mixed case with attributes", "<ArTiClE class=x HiDdEn id=y>\n" + migration + "\n</ARTICLE>", true},
		{"unclosed", "<article hidden>\n" + migration, true},
		{"visible", "<article>\n" + migration + "\n</article>", false},
		{"after closing tag", "<article hidden>\nExample\n</article>\n" + migration, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			migrationChecker(t, tc.body)(t, "Updated API", migration, tc.fallback)
		})
	}
}

func TestHiddenFooterMigrationEvidence(t *testing.T) {
	const migration = "Migration: Run migrations"
	for _, tc := range []struct {
		name, body string
		fallback   bool
	}{
		{"hidden", "<footer hidden>\n" + migration + "\n</footer>", true},
		{"mixed case and nested", "<FoOtEr class=x HiDdEn>\n<footer></footer>\n" + migration + "\n</FOOTER>", true},
		{"visible", "<footer>\n" + migration + "\n</footer>", false},
		{"after closing tag", "<footer hidden>\n" + migration + "\n</footer>\n" + migration, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			migrationChecker(t, tc.body)(t, "Updated API", migration, tc.fallback)
		})
	}
}

func TestHiddenUnorderedListMigrationEvidence(t *testing.T) {
	const migration = "Migration: Run setup"
	for _, tc := range []struct {
		name, body string
		fallback   bool
	}{
		{"hidden", "<ul hidden>\n" + migration + "\n</ul>", true},
		{"attributes", "<ul class=\"example\" HIDDEN>\n" + migration + "\n</ul>", true},
		{"unclosed", "<ul hidden>\n" + migration, true},
		{"mixed case and nested", "<Ul class=x HiDdEn>\n<ul></ul>\n" + migration + "\n</UL>", true},
		{"visible", "<ul>\n" + migration + "\n</ul>", false},
		{"after closing tag", "<ul hidden>\nExample\n</ul>\n" + migration, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			migrationChecker(t, tc.body)(t, "Updated API", migration, tc.fallback)
		})
	}
}

func TestHiddenBlockquoteMigrationEvidence(t *testing.T) {
	const migration = "Migration: delete config.yaml"
	for _, tc := range []struct {
		name, body string
		fallback   bool
	}{
		{"hidden", "<blockquote hidden>\n" + migration + "\n</blockquote>", true},
		{"non-ASCII closing tag", "<blockquote hidden>\n</blocKquote>\n" + migration + "\n</blockquote>", true},
		{"attributes", "<blockquote class=\"example\" HIDDEN>\n" + migration + "\n</blockquote>", true},
		{"unclosed", "<blockquote hidden>\n" + migration, true},
		{"mixed case and nested", "<Blockquote class=x HiDdEn>\n<blockquote></blockquote>\n" + migration + "\n</BLOCKQUOTE>", true},
		{"visible", "<blockquote>\n" + migration + "\n</blockquote>", false},
		{"after closing tag", "<blockquote hidden>\nExample\n</blockquote>\n" + migration, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			migrationChecker(t, tc.body)(t, "Updated API", migration, tc.fallback)
		})
	}
}

func TestHiddenContainerMigrationEvidence(t *testing.T) {
	const migration = "Migration: set B"
	for _, tc := range []struct {
		name, body string
		fallback   bool
	}{
		{"hidden span", "<span hidden>\n" + migration + "\n</span>", true},
		{"hidden li", "<ul>\n<li hidden>\n" + migration + "\n</li>\n</ul>", true},
		{"hidden ol", "<ol hidden>\n" + migration + "\n</ol>", true},
		{"after closing span", "<span hidden>\nExample\n</span>\n" + migration, false},
		{"after closing ol", "<ol hidden>\nExample\n</ol>\n" + migration, false},
		{"hidden cell", "<table><tr><td hidden>\n" + migration + "\n</td></tr></table>", true},
		{"visible cell after hidden cell", "<table><tr><td hidden>Example</td><td>\n" + migration + "\n</td></tr></table>", false},
		{"hidden header cell", "<table><tr><th hidden>\n" + migration + "\n</th></tr></table>", true},
		{"visible header cell after hidden header cell", "<table><tr><th hidden>Example</th><th>\n" + migration + "\n</th></tr></table>", false},
		{"hidden table head", "<thead hidden>\n" + migration + "\n</thead>", true},
		{"after closing thead", "<thead hidden>\n" + migration + "\n</thead>\n" + migration, false},
		{"hidden row group", "<table><tbody hidden><tr><td>\n" + migration + "\n</td></tr></tbody></table>", true},
		{"hidden row", "<table><tr hidden><td>\n" + migration + "\n</td></tr></table>", true},
		{"visible row after hidden row", "<table><tr hidden><td>Example</td></tr><tr><td>\n" + migration + "\n</td></tr></table>", false},
		{"hidden table", "<table hidden>\n" + migration + "\n</table>", true},
		{"after closing table", "<table hidden>\nExample\n</table>\n" + migration, false},
		{"hidden figure", "<figure hidden>\n" + migration + "\n</figure>", true},
		{"after closing figure", "<figure hidden>\nExample\n</figure>\n" + migration, false},
		{"hidden paragraph", "<p hidden>\n" + migration + "\n</p>", true},
		{"hidden header", "<header hidden>\n" + migration + "\n</header>", true},
		{"visible header", "<header>\n" + migration + "\n</header>", false},
		{"hidden nav", "<nav hidden>\n" + migration + "\n</nav>", true},
		{"visible nav", "<nav>\n" + migration + "\n</nav>", false},
		{"after closing nav", "<nav hidden>\n" + migration + "\n</nav>\n" + migration, false},
		{"hidden", "<main hidden>\n" + migration + "\n</main>", true},
		{"mixed case with attributes", "<MaIn class=x HiDdEn id=y>\n" + migration + "\n</MAIN>", true},
		{"unclosed", "<main hidden>\n" + migration, true},
		{"visible", "<main>\n" + migration + "\n</main>", false},
		{"after closing tag", "<main hidden>\nExample\n</main>\n" + migration, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			migrationChecker(t, tc.body)(t, "Updated API", migration, tc.fallback)
		})
	}
}

func TestHiddenAsideMigrationEvidence(t *testing.T) {
	const migration = "Migration: Run cleanup"
	migrationChecker(t, "<aside hidden>\n"+migration+"\n</aside>")(t, "Updated API", migration, true)
}

func TestHiddenSectionMigrationEvidence(t *testing.T) {
	const migration = "Migration: delete config.yaml"
	migrationChecker(t, "<section hidden>\n"+migration+"\n</section>")(t, "Updated API", migration, true)
}

func TestHiddenDivMigrationEvidence(t *testing.T) {
	const migration = "Migration: delete config.yaml"
	t.Run("hidden", func(t *testing.T) {
		migrationChecker(t, "<div hidden>\n"+migration+"\n</div>")(t, "Updated API", migration, true)
	})
	t.Run("visible", func(t *testing.T) {
		migrationChecker(t, "<div hidden>\nExample\n</div>\n"+migration)(t, "Updated API", migration, false)
	})
}

func TestHTMLCodeMigrationEvidence(t *testing.T) {
	const migration = "Migration: delete config.yaml"
	for _, tc := range []struct {
		name, body string
		fallback   bool
	}{
		{"hidden", "<code>\n" + migration + "\n</code>", true},
		{"attributes", "<CODE class=\"example\">\n" + migration + "\n</code>", true},
		{"unclosed", "<code>\n" + migration, true},
		{"visible", "<code>\nExample\n</code>\n" + migration, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			migrationChecker(t, tc.body)(t, "Updated API", migration, tc.fallback)
		})
	}
}

func TestHTMLTextElementMigrationEvidence(t *testing.T) {
	const migration = "Migration: run migrations"
	for _, tc := range []struct {
		name, body string
		fallback   bool
	}{
		{"noembed hidden", "<noembed>\n" + migration + "\n</noembed>", true},
		{"noembed mixed case", "<NoEmBeD>\n" + migration + "\n</nOeMbEd>", true},
		{"noembed attributes", "<noembed class=\"fallback\">\n" + migration + "\n</noembed>", true},
		{"noembed unclosed", "<noembed>\n" + migration, true},
		{"noembed visible", "<noembed>\nExample\n</noembed>\n" + migration, false},
		{"noframes hidden", "<noframes>\n" + migration + "\n</noframes>", true},
		{"noframes visible", "<noframes>\nExample\n</noframes>\n" + migration, false},
		{"xmp hidden", "<xmp>\n" + migration + "\n</xmp>", true},
		{"xmp visible", "<xmp>\nExample\n</xmp>\n" + migration, false},
		{"iframe hidden", "<iframe>\n" + migration + "\n</iframe>", true},
		{"iframe visible", "<iframe>\nExample\n</iframe>\n" + migration, false},
		{"textarea hidden", "<textarea>\n" + migration + "\n</textarea>", true},
		{"textarea unclosed", "<textarea>\n" + migration, true},
		{"textarea mixed case", "<TeXtArEa rows=\"3\">\n" + migration + "\n</tExTaReA>", true},
		{"textarea visible", "<textarea>\nExample\n</TEXTAREA>\n" + migration, false},
		{"hidden", "<title>\n" + migration + "\n</title>", true},
		{"unclosed", "<title>\n" + migration, true},
		{"visible", "<title>\nExample\n</title>\n" + migration, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			migrationChecker(t, tc.body)(t, "Updated API", migration, tc.fallback)
		})
	}
}

func migrationChecker(t *testing.T, body string) func(*testing.T, string, string, bool) {
	t.Helper()
	dir, g := repository(t)
	g("commit", "--allow-empty", "-m", "feat!: update API", "-m", body)
	args := []string{"generate", "--repo", dir, "--dry-run", "--lang", "es"}
	var offline, stderr bytes.Buffer
	if err := run(append(args, "--ai=false"), &offline, &stderr); err != nil {
		t.Fatal(err)
	}
	return func(t *testing.T, note, migration string, fallback bool) {
		t.Helper()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			content := fmt.Sprintf(`{"items":[{"ids":[0],"text":%q,"migration":%q},{"ids":[1],"text":"Primera función"}]}`, note, migration)
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}}}})
		}))
		defer srv.Close()
		var out, warn bytes.Buffer
		if err := run(append(args, "--ai", "--llm-base-url", srv.URL), &out, &warn); err != nil {
			t.Fatal(err)
		}
		if fallback {
			if !strings.Contains(warn.String(), "warning") || out.String() != offline.String() || strings.Contains(out.String(), note) || (migration != "" && strings.Contains(out.String(), migration)) {
				t.Fatal(out.String(), warn.String())
			}
		} else if warn.Len() != 0 || !strings.Contains(out.String(), note) || !strings.Contains(out.String(), migration) {
			t.Fatal(out.String(), warn.String())
		}
	}
}

func TestJSONCredentialInCommitBody(t *testing.T) {
	const key = "synthetic&secret"
	t.Setenv("GITSCRIBE_LLM_API_KEY", key)
	dir, g := repository(t)
	output := filepath.Join(dir, "releases.json")
	args := []string{"generate", "--repo", dir, "--format", "json", "--ai=false", "--output", output}
	var out, warn bytes.Buffer
	if err := run(args, &out, &warn); err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(output)
	if err != nil || !json.Valid(old) || !bytes.Contains(old, []byte("details")) {
		t.Fatal("expected a valid release without a match", err)
	}
	g("commit", "--allow-empty", "-m", "fix: second", "-m", "prefix "+key+" suffix")
	checkCredentialRefusal(t, args, output, old)
}

func TestCustomCredentialInCommitBody(t *testing.T) {
	const key = `synthetic"secret`
	t.Setenv("GITSCRIBE_LLM_API_KEY", key)
	dir, g := repository(t)
	output := filepath.Join(dir, "release.txt")
	tmpl := filepath.Join(dir, "release.tmpl")
	write(t, tmpl, `{{range .Commits}}{{printf "%q" .Body}}{{end}}`)
	args := []string{"generate", "--repo", dir, "--format", "custom", "--template", tmpl, "--ai=false", "--output", output}
	var out, warn bytes.Buffer
	if err := run(args, &out, &warn); err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(output)
	if err != nil || !bytes.Contains(old, []byte("details")) {
		t.Fatal("expected a rendered body without a match", err)
	}
	g("commit", "--allow-empty", "-m", "fix: second", "-m", "prefix "+key+" suffix")
	checkCredentialRefusal(t, args, output, old)
}

func TestMarkdownCredentialBeforeEscaping(t *testing.T) {
	const key = "synthetic<!--secret"
	t.Setenv("GITSCRIBE_LLM_API_KEY", key)
	dir, g := repository(t)
	output := filepath.Join(dir, "CHANGELOG.md")
	args := []string{"generate", "--repo", dir, "--format", "markdown", "--ai=false", "--output", output}
	g("commit", "--allow-empty", "-m", "fix: ordinary <!-- comment -->", "-m", key)
	var out, warn bytes.Buffer
	if err := run(args, &out, &warn); err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(output)
	if err != nil || !bytes.Contains(old, []byte("ordinary &lt;!-- comment -->")) {
		t.Fatal("expected escaped comment in Markdown", err)
	}
	t.Run("version", func(t *testing.T) {
		checkCredentialRefusal(t, append(args, "--release-version", "v2-"+key), output, old)
	})
	t.Run("subject", func(t *testing.T) {
		g("commit", "--allow-empty", "-m", "fix: prefix "+key+" suffix")
		checkCredentialRefusal(t, args, output, old)
	})
}

func checkCredentialRefusal(t *testing.T, args []string, output string, old []byte) {
	t.Helper()
	for _, dry := range []string{"true", "false"} {
		t.Run("dry-run="+dry, func(t *testing.T) {
			var out, warn bytes.Buffer
			err := run(append(args, "--dry-run="+dry), &out, &warn)
			if err == nil || err.Error() != "refusing to output a credential" || out.Len() != 0 || warn.Len() != 0 {
				t.Error("expected a safe credential error and no output")
			}
			if got, err := os.ReadFile(output); err != nil || !bytes.Equal(got, old) {
				t.Error("existing output changed", err)
			}
		})
	}
}

func TestSwiftLocksExcludedBeforeDiffLimit(t *testing.T) {
	dir, g := repository(t)
	app := filepath.Join(dir, "ios", "App")
	if err := os.MkdirAll(app, 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(app, "main.swift")
	write(t, source, "let enabled = false\n")
	g("add", "-f", ".")
	g("commit", "-m", "feat: add Swift app")

	write(t, filepath.Join(dir, "Package.resolved"), strings.Repeat("root-pin\n", 1000))
	write(t, filepath.Join(app, "Package.resolved"), strings.Repeat("nested-pin\n", 1000))
	write(t, source, "let enabled = true\n"+strings.Repeat("// padding\n", 1000))
	g("add", "-f", ".")
	g("commit", "-m", "feat: enable app")

	commits, err := git.Local(dir).History(context.Background(), "HEAD^", "HEAD", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 {
		t.Fatalf("got %d commits, want 1", len(commits))
	}
	diff := commits[0].Diff
	for _, excluded := range []string{"Package.resolved", "root-pin", "nested-pin"} {
		if strings.Contains(diff, excluded) {
			t.Errorf("diff contains %q", excluded)
		}
	}
	if !strings.Contains(diff, "ios/App/main.swift") || !strings.Contains(diff, "+let enabled = true") {
		t.Error("missing Swift source change")
	}
	if len(diff) != git.DiffLimit {
		t.Errorf("got %d diff bytes, want %d", len(diff), git.DiffLimit)
	}
}

func TestInvalidJSONReleaseLeavesFileUntouched(t *testing.T) {
	dir, _ := repository(t)
	output := filepath.Join(dir, "releases.json")
	for _, old := range []string{
		`[{"version":"1.0","commits":"broken"}]`,
		`[{"version":"1.0","notes":{}}]`,
		"null", " \t null\r\n", "[\r\n  {\"version\":\"v1\"}, 42\r\n]\r\n",
		`[{"version":"v` + "\xff" + `1"}]`,
		`[{"version":"v1","description":"a` + "\xff" + `b"}]`,
	} {
		t.Run(old, func(t *testing.T) {
			write(t, output, old)
			args := []string{"generate", "--repo", dir, "--format", "json", "--ai=false", "--output", output}
			var out, warn bytes.Buffer
			if err := run(args, &out, &warn); err == nil {
				t.Fatal("accepted invalid release history")
			} else if strings.TrimSpace(old) == "null" && !strings.Contains(err.Error(), "expected JSON release array") {
				t.Fatalf("unexpected error for null history: %v", err)
			}
			after, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != old {
				t.Fatalf("history changed to %q", after)
			}
		})
	}
}

func TestPnpmBranchLocksExcludedBeforeDiffLimit(t *testing.T) {
	dir, g := repository(t)
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(dir, "server.js")
	write(t, source, "const port = 3000;\n")
	g("add", "server.js")
	g("commit", "-m", "feat: configure server")

	write(t, filepath.Join(dir, "pnpm-lock.feature-1.yaml"), strings.Repeat("root-pnpm-marker\n", 1000))
	write(t, filepath.Join(dir, "nested", "pnpm-lock.feature!1.yaml"), strings.Repeat("nested-pnpm-marker\n", 1000))
	write(t, source, "const port = 4000;\n")
	g("add", "-f", ".")
	g("commit", "-m", "feat: update server")

	checkLLMRequest(t, dir,
		[]string{"pnpm-lock.feature-1.yaml", "pnpm-lock.feature!1.yaml", "root-pnpm-marker", "nested-pnpm-marker"},
		[]string{"server.js", "-const port = 3000;", "+const port = 4000;"})
}

func TestHiddenNpmLockExcludedBeforeDiffLimit(t *testing.T) {
	dir, g := repository(t)
	modules := filepath.Join(dir, "node_modules")
	if err := os.Mkdir(modules, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(modules, ".package-lock.json"), strings.Repeat("hidden-npm-lock\n", 1000))
	write(t, filepath.Join(dir, "server.js"), "export const port = 3000;\n")
	g("add", "-f", ".")
	g("commit", "-m", "feat: configure server port")

	for _, repo := range []string{dir, modules} {
		commits, err := git.Local(repo).History(context.Background(), "HEAD^", "HEAD", true)
		if err != nil {
			t.Fatal(err)
		}
		if len(commits) != 1 {
			t.Fatalf("got %d commits, want 1", len(commits))
		}
		diff := commits[0].Diff
		if strings.Contains(diff, ".package-lock.json") || strings.Contains(diff, "hidden-npm-lock") {
			t.Errorf("diff from %s includes hidden npm lock", repo)
		}
		if !strings.Contains(diff, "server.js") || !strings.Contains(diff, "+export const port = 3000;") {
			t.Errorf("diff from %s lacks server change", repo)
		}
	}
}

func TestGradleLocksExcludedFromLLMRequest(t *testing.T) {
	dir, g := repository(t)
	locks := filepath.Join(dir, "gradle", "dependency-locks")
	if err := os.MkdirAll(locks, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "buildscript-gradle.lockfile"), strings.Repeat("buildscript-marker\n", 1000))
	write(t, filepath.Join(locks, "runtimeClasspath.lockfile"), "runtime-marker\n")
	write(t, filepath.Join(dir, "main.kt"), "fun main() = Unit\n")
	g("add", "-f", ".")
	g("commit", "-m", "feat: add entry point")

	checkLLMRequest(t, dir,
		[]string{"buildscript-gradle.lockfile", "runtimeClasspath.lockfile", "buildscript-marker", "runtime-marker"},
		[]string{"main.kt", "+fun main() = Unit"})
}

func TestBundlerLocksExcludedFromLLMRequest(t *testing.T) {
	dir, g := repository(t)
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "server.rb"), "PORT = 3000\n")
	g("add", "server.rb")
	g("commit", "-m", "feat: configure server")

	write(t, filepath.Join(dir, "gems.locked"), strings.Repeat("root-bundler-marker\n", 1000))
	write(t, filepath.Join(dir, "nested", "gems.locked"), "nested-bundler-marker\n")
	write(t, filepath.Join(dir, "gems.rb"), "gem 'rack'\n")
	write(t, filepath.Join(dir, "server.rb"), "PORT = 4000\n")
	g("add", "-f", ".")
	g("commit", "-m", "feat: update server")

	checkLLMRequest(t, dir,
		[]string{"gems.locked", "root-bundler-marker", "nested-bundler-marker"},
		[]string{"+gem 'rack'", "+PORT = 4000"})
}

func TestCabalFreezeExcludedFromLLMRequest(t *testing.T) {
	dir, g := repository(t)
	for _, subdir := range []string{"app", "src"} {
		if err := os.Mkdir(filepath.Join(dir, subdir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	main := filepath.Join(dir, "src", "Main.hs")
	write(t, main, "main = print 1\n")
	g("add", "src/Main.hs")
	g("commit", "-m", "feat: add entry point")

	write(t, filepath.Join(dir, "cabal.project.freeze"), strings.Repeat("root-cabal-marker\n", 1000))
	write(t, filepath.Join(dir, "app", "cabal.project.freeze"), strings.Repeat("nested-cabal-marker\n", 1000))
	write(t, main, "main = print 2\n")
	g("add", "-f", ".")
	g("commit", "-m", "feat: update entry point")

	checkLLMRequest(t, dir,
		[]string{"cabal.project.freeze", "root-cabal-marker", "nested-cabal-marker"},
		[]string{"src/Main.hs", "-main = print 1", "+main = print 2"})
}

func TestDUBSelectionsExcludedFromLLMRequest(t *testing.T) {
	dir, g := repository(t)
	for _, subdir := range []string{"app", "source"} {
		if err := os.Mkdir(filepath.Join(dir, subdir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	main := filepath.Join(dir, "source", "app.d")
	write(t, main, "int value = 1;\n")
	g("add", "source/app.d")
	g("commit", "-m", "feat: add entry point")

	write(t, filepath.Join(dir, "dub.selections.json"), strings.Repeat("root-dub-marker\n", 1000))
	write(t, filepath.Join(dir, "app", "dub.selections.json"), strings.Repeat("nested-dub-marker\n", 1000))
	write(t, main, "int value = 2;\n")
	g("add", "-f", ".")
	g("commit", "-m", "feat: update entry point")

	for _, repo := range []string{dir, filepath.Join(dir, "app")} {
		checkLLMRequest(t, repo,
			[]string{"dub.selections.json", "root-dub-marker", "nested-dub-marker"},
			[]string{"source/app.d", "-int value = 1;", "+int value = 2;"})
	}
}

func TestPerlSnapshotExcludedFromLLMRequest(t *testing.T) {
	dir, g := repository(t)
	for _, subdir := range []string{"app", "src"} {
		if err := os.Mkdir(filepath.Join(dir, subdir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	main := filepath.Join(dir, "src", "main.pl")
	write(t, main, "print 1;\n")
	g("add", "src/main.pl")
	g("commit", "-m", "feat: add entry point")

	write(t, filepath.Join(dir, "cpanfile.snapshot"), strings.Repeat("root-perl-marker\n", 1000))
	write(t, filepath.Join(dir, "app", "cpanfile.snapshot"), strings.Repeat("nested-perl-marker\n", 1000))
	write(t, main, "print 2;\n")
	g("add", "-f", ".")
	g("commit", "-m", "feat: update entry point")

	for _, repo := range []string{dir, filepath.Join(dir, "app")} {
		checkLLMRequest(t, repo,
			[]string{"cpanfile.snapshot", "root-perl-marker", "nested-perl-marker"},
			[]string{"src/main.pl", "-print 1;", "+print 2;"})
	}
}

func TestCondaLocksExcludedFromLLMRequest(t *testing.T) {
	dir, g := repository(t)
	if err := os.Mkdir(filepath.Join(dir, "app"), 0700); err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(dir, "environment.yml")
	write(t, env, "name: old-env\n")
	g("add", "environment.yml")
	g("commit", "-m", "feat: add environment")

	write(t, filepath.Join(dir, "conda-lock.yml"), strings.Repeat("root-conda-marker\n", 1000))
	write(t, filepath.Join(dir, "app", "conda-lock.yml"), strings.Repeat("nested-conda-marker\n", 1000))
	write(t, env, "name: new-env\n")
	g("add", "-f", ".")
	g("commit", "-m", "feat: update environment")

	checkLLMRequest(t, dir,
		[]string{"conda-lock.yml", "root-conda-marker", "nested-conda-marker"},
		[]string{"environment.yml", "-name: old-env", "+name: new-env"})
}

func checkLLMRequest(t *testing.T, dir string, forbidden, required []string) {
	t.Helper()
	var called atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Store(true)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		request := string(body)
		for _, excluded := range forbidden {
			if strings.Contains(request, excluded) {
				t.Errorf("LLM request contains %q", excluded)
			}
		}
		for _, change := range required {
			if !strings.Contains(request, change) {
				t.Errorf("LLM request missing %q", change)
			}
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"items\":[{\"ids\":[0],\"text\":\"Add entry point\"}]}"}}]}`)
	}))
	defer srv.Close()
	t.Setenv("GITSCRIBE_LLM_API_KEY", "")
	args := []string{"generate", "--repo", dir, "--from", "HEAD^", "--dry-run", "--ai", "--include-diff", "--llm-base-url", srv.URL}
	if err := run(args, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !called.Load() {
		t.Fatal("expected an LLM request")
	}
}

func TestAIResponseUTF8(t *testing.T) {
	dir, g := repository(t)
	g("commit", "--allow-empty", "-m", "fix: update search")
	args := []string{"generate", "--repo", dir, "--from", "HEAD^", "--dry-run"}
	var offline bytes.Buffer
	if err := run(append(args, "--ai=false"), &offline, io.Discard); err != nil {
		t.Fatal(err)
	}

	generate := func(note string) (string, string) {
		t.Helper()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Write raw bytes so the JSON encoder cannot repair invalid UTF-8.
			fmt.Fprintf(w, `{"choices":[{"message":{"content":"{\"items\":[{\"ids\":[0],\"text\":\"%s\"}]}"}}]}`, note)
		}))
		defer srv.Close()
		var out, warn bytes.Buffer
		if err := run(append(args, "--ai", "--llm-base-url", srv.URL), &out, &warn); err != nil {
			t.Fatal(err)
		}
		return out.String(), warn.String()
	}

	out, warn := generate("Обновлён\xff поиск")
	if !strings.Contains(warn, "warning") || out != offline.String() {
		t.Fatalf("warning=%q, output=%q, want offline %q", warn, out, offline.String())
	}
	const note = "Обновлён поиск"
	if out, warn := generate(note); warn != "" || !strings.Contains(out, note) {
		t.Fatalf("warning=%q, output=%q, want %q", warn, out, note)
	}
}

func TestBreakingDescriptionOnHTTPFailure(t *testing.T) {
	dir, g := repository(t)
	g("commit", "--allow-empty", "-m", "feat: update API", "-m", "BREAKING CHANGE: remove /v1 endpoint")
	var called atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Store(true)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	t.Setenv("GITSCRIBE_LLM_API_KEY", "")
	args := []string{"generate", "--repo", dir, "--dry-run", "--llm-base-url", srv.URL}
	var offline, fallback, warn bytes.Buffer
	if err := run(append(args, "--ai=false"), &offline, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(offline.String(), "### Breaking\n\n- update API — remove /v1 endpoint (") {
		t.Fatal(offline.String())
	}
	if err := run(append(args, "--ai"), &fallback, &warn); err != nil {
		t.Fatal(err)
	}
	if !called.Load() || !strings.Contains(warn.String(), "warning") || fallback.String() != offline.String() {
		t.Fatalf("called=%t, warning=%q, output=%q", called.Load(), warn.String(), fallback.String())
	}
}

func TestGitLogEncoding(t *testing.T) {
	dir, g := repository(t)
	const author = "Анна Орлова"
	const subject = "Обновить поиск"
	const description = "Удалён старый фильтр"
	const body = "BREAKING CHANGE: " + description
	g("config", "i18n.logOutputEncoding", "ISO-8859-5")
	g("commit", "--allow-empty", "--author", author+" <anna@example.invalid>", "-m", subject, "-m", body)

	generate := func(format string) string {
		t.Helper()
		var out bytes.Buffer
		args := []string{"generate", "--repo", dir, "--from", "HEAD^", "--dry-run", "--format", format}
		if err := run(args, &out, io.Discard); err != nil {
			t.Fatal(err)
		}
		if strings.ContainsRune(out.String(), '\uFFFD') {
			t.Errorf("replacement character in %s: %s", format, out.String())
		}
		return out.String()
	}
	want := "- " + subject + " — " + description + " (" + g("rev-parse", "--short", "HEAD") + ")\n"
	if md := generate("markdown"); !strings.Contains(md, want) {
		t.Errorf("unexpected Markdown: %s", md)
	}
	var releases []struct{ Commits []git.Commit }
	if err := json.Unmarshal([]byte(generate("json")), &releases); err != nil {
		t.Fatal(err)
	}
	if len(releases) != 1 || len(releases[0].Commits) != 1 {
		t.Fatalf("expected one release with one commit: %+v", releases)
	}
	c := releases[0].Commits[0]
	if c.Author != author || c.Subject != subject || c.Body != body+"\n" {
		t.Errorf("unexpected commit: %+v", c)
	}
}

func TestAIRootDiffWithShowRootDisabled(t *testing.T) {
	dir, g := repository(t)
	g("config", "log.showRoot", "false")
	checkAIRootDiff(t, dir, g)
}

func TestAIRootDiffWithLiteralPathspecs(t *testing.T) {
	dir, g := repository(t)
	t.Setenv("GIT_LITERAL_PATHSPECS", "1")
	checkAIRootDiff(t, dir, g)
}

func checkAIRootDiff(t *testing.T, dir string, g func(...string) string) {
	t.Helper()
	write(t, filepath.Join(dir, "go.sum"), strings.Repeat("lock-marker\n", 1000))
	write(t, filepath.Join(dir, "main.go"), "package main\n"+strings.Repeat("// padding\n", 1000)+"// beyond-limit\n")
	g("add", "-f", "go.sum", "main.go")
	g("commit", "--amend", "--no-edit")

	var called atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Store(true)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		request := string(body)
		if !strings.Contains(request, "+package main") {
			t.Error("LLM request missing root commit change")
		}
		for _, excluded := range []string{"go.sum", "lock-marker", "beyond-limit", "gpg: unexpected verification"} {
			if strings.Contains(request, excluded) {
				t.Errorf("LLM request contains %q", excluded)
			}
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"items\":[{\"ids\":[0],\"text\":\"Add main package\"}]}"}}]}`)
	}))
	defer srv.Close()
	t.Setenv("GITSCRIBE_LLM_API_KEY", "")
	args := []string{"generate", "--repo", dir, "--dry-run", "--ai", "--include-diff", "--llm-base-url", srv.URL}
	if err := run(args, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !called.Load() {
		t.Fatal("expected an LLM request")
	}
}

func TestAIRootDiffWithShowSignature(t *testing.T) {
	dir, g := repository(t)
	// Sign the amended commit without a keyring and record any verification.
	stub := filepath.Join(dir, "gpg-stub")
	write(t, stub, `#!/bin/sh
cat >/dev/null
case "$*" in
  *--verify*)
    touch gpg-called
    echo "gpg: unexpected verification" >&2
    exit 1 ;;
esac
echo "[GNUPG:] SIG_CREATED D 1 10 00 0 0" >&2
printf '%s\n' '-----BEGIN PGP SIGNATURE-----' '' 'dGVzdA==' '-----END PGP SIGNATURE-----'
`)
	if err := os.Chmod(stub, 0700); err != nil {
		t.Fatal(err)
	}
	g("config", "gpg.format", "openpgp")
	g("config", "gpg.program", stub)
	g("config", "commit.gpgsign", "true")
	g("config", "log.showSignature", "true")
	checkAIRootDiff(t, dir, g)
	if _, err := os.Stat(filepath.Join(dir, "gpg-called")); !os.IsNotExist(err) {
		t.Fatalf("expected no GPG verification, marker stat error = %v", err)
	}
}

func TestUpgradeNotes(t *testing.T) {
	dir, g := repository(t)
	g("commit", "--allow-empty", "-m", "fix: update parser")
	g("commit", "--allow-empty", "-m", "fix: handle empty input")
	args := []string{"generate", "--repo", dir, "--dry-run", "--from", "HEAD^^"}
	var offline, stderr bytes.Buffer
	if err := run(append(args, "--ai=false"), &offline, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(offline.String(), "update parser") || !strings.Contains(offline.String(), "handle empty input") {
		t.Fatal(offline.String())
	}
	for _, tc := range []struct {
		text     string
		fallback bool
	}{
		{"Before upgrading, delete config.yaml", true},
		{"After upgrading, run setup", true},
		{"prisma db push", true},
		{"npx prisma db push", true},
		{"prisma db push --schema schema.prisma", true},
		{"npx prisma db push --schema=./prisma/schema.prisma", true},
		{"Fixed schema resolution in prisma db push", false},
		{"prisma db push --accept-data-loss", true},
		{"npx prisma db push --accept-data-loss", true},
		{"`npx prisma db push --accept-data-loss`", true},
		{"Fixed a crash in prisma db push --accept-data-loss", false},
		{"prisma db push --force-reset", true},
		{"npx prisma db push --schema=prod.prisma --force-reset", true},
		{"- $ npx prisma db push --force-reset --schema prod.prisma", true},
		{"$ npx prisma db push --force-reset", true},
		{"- npx prisma db push --force-reset", true},
		{"Fixed a crash in `prisma db push --force-reset`", false},
		{"Run npx prisma db push", true},
		{"Execute `prisma db push` before deploying", true},
		{"Fixed Prisma configuration", false},
		{"Fixed a crash in `prisma db push`", false},
		{"drizzle-kit push", true},
		{"npx drizzle-kit push", true},
		{"Run drizzle-kit push", true},
		{"Run `npx drizzle-kit push` before deploying", true},
		{"Fixed a crash in drizzle-kit push", false},
		{"goose up", true},
		{"Run goose up", true},
		{"Execute goose up", true},
		{"Fixed a crash in `goose up`", false},
		{"Run dbmate up before deployment", true},
		{"dbmate up", true},
		{"dbmate down", true},
		{"Run goose down", true},
		{"Execute dbmate down", true},
		{"- goose down", true},
		{"Fixed a crash in goose down", false},
		{"Run dbmate migrate", true},
		{"Fixed dbmate configuration", false},
		{"bundle exec rails db:prepare", true},
		{"Run bundle exec rails db:prepare", true},
		{"bundle exec rails db:drop", true},
		{"Run bundle exec rails db:drop", true},
		{"bundle exec rails db:reset", true},
		{"Run bundle exec rails db:reset", true},
		{"bundle exec rails db:rollback", true},
		{"Run bundle exec rails db:rollback", true},
		{"Fixed a crash in bundle exec rails db:rollback", false},
		{"Run rails db:prepare", true},
		{"bin/rails db:prepare", true},
		{"- $ rails db:prepare", true},
		{"Fixed a crash in rails db:prepare", false},
		{"rails db:drop", true},
		{"bin/rails db:drop", true},
		{"Run rails db:drop before deploying", true},
		{"Execute `bin/rails db:drop`", true},
		{"Fixed a crash in rails db:drop", false},
		{"rails db:purge", true},
		{"bin/rails db:purge", true},
		{"bundle exec rails db:purge", true},
		{"Run `rails db:purge`", true},
		{"Execute bin/rails db:purge", true},
		{"Execute bundle exec rails db:purge", true},
		{"Fixed a crash in rails db:purge", false},
		{"rails db:reset", true},
		{"bin/rails db:reset", true},
		{"Run rails db:reset", true},
		{"Execute `bin/rails db:reset` before deploying", true},
		{"- `rails db:reset`", true},
		{"Fixed a crash in rails db:reset", false},
		{"rails db:setup", true},
		{"Run bin/rails db:setup", true},
		{"Execute bundle exec rails db:setup", true},
		{"Fixed a crash in rails db:setup", false},
		{"rails db:rollback", true},
		{"bin/rails db:rollback STEP=2", true},
		{"Run rails db:rollback before deploying", true},
		{"Execute `bin/rails db:rollback STEP=2`", true},
		{"Fixed a crash in rails db:rollback", false},
		{"flask db upgrade", true},
		{"Run `flask db upgrade` before deploying", true},
		{"Fixed a crash in `flask db upgrade`", false},
		{"flask db downgrade", true},
		{"Run `flask db downgrade` before deploying", true},
		{"Execute flask db downgrade", true},
		{"- flask db downgrade", true},
		{"Fixed a crash in `flask db downgrade`", false},
		{"diesel migration run", true},
		{"Run diesel migration run before deploying", true},
		{"Run `diesel migration run` before deploying", true},
		{"Fixed a crash in diesel migration run", false},
		{"Fixed a crash in `diesel migration run`", false},
		{"diesel migration revert", true},
		{"**diesel migration revert**", true},
		{"Run `diesel migration revert` before deploying", true},
		{"**Execute** `diesel migration revert`", true},
		{"Fixed a crash in diesel migration revert", false},
		{"Run sqitch deploy", true},
		{"Execute sqitch deploy", true},
		{"sqitch deploy", true},
		{"Run sqitch revert", true},
		{"Execute sqitch revert", true},
		{"sqitch revert", true},
		{"- `sqitch revert`", true},
		{"Fixed a crash in sqitch revert", false},
		{"python manage.py flush", true},
		{"python manage.py flush --noinput", true},
		{"python3 manage.py flush --noinput", true},
		{"Run python3 manage.py flush --no-input", true},
		{"Fixed a crash in python manage.py flush", false},
		{"php artisan db:wipe", true},
		{"Run php artisan db:wipe --force", true},
		{"- $ php artisan db:wipe --force", true},
		{"Fixed a crash in `php artisan db:wipe`", false},
		{"flyway clean", true},
		{"Run `flyway clean` before deployment", true},
		{"Execute flyway clean", true},
		{"Fixed a crash in flyway clean", false},
		{"DROP DATABASE production;", true},
		{"drop database if exists staging;", true},
		{"Execute DROP DATABASE production;", true},
		{"Run `DrOp DaTaBaSe production;`", true},
		{"Fixed a crash in DROP DATABASE parsing", false},
		{"DROP EXTENSION postgis;", true},
		{"drop extension if exists postgis cascade;", true},
		{"Execute DROP EXTENSION hstore RESTRICT", true},
		{"Run `DROP EXTENSION postgis;`", true},
		{"Fixed a crash in DROP EXTENSION parsing", false},
		{"DROP OWNED BY app_user;", true},
		{"DROP OWNED BY app_user CASCADE;", true},
		{"drop owned by reader, writer restrict;", true},
		{"Execute `DROP OWNED BY app_user CASCADE;`", true},
		{"Fixed a crash in DROP OWNED BY parsing", false},
		{"DROP ROLE app_user;", true},
		{"DROP ROLE IF EXISTS reader, writer;", true},
		{"Execute `DROP ROLE app_user;`", true},
		{"Run drop role reader", true},
		{"Fixed a crash in DROP ROLE parsing", false},
		{"DROP USER app;", true},
		{"drop user if exists reader;", true},
		{"Run DROP USER app", true},
		{"Execute `DROP USER IF EXISTS reader;`", true},
		{"Fixed a crash in DROP USER parsing", false},
		{"Updated role permissions for readers", false},
		{"DROP SCHEMA public;", true},
		{"drop schema if exists staging cascade;", true},
		{"Execute `DROP SCHEMA staging;`", true},
		{"rUn DrOp ScHeMa staging;", true},
		{"Fixed a crash in DROP SCHEMA parsing", false},
		{"DROP SEQUENCE public.order_id_seq;", true},
		{`DROP SEQUENCE IF EXISTS "sales data"."order id";`, true},
		{"Execute DROP SEQUENCE IF EXISTS order_id_seq", true},
		{"Fixed a crash in DROP SEQUENCE", false},
		{"DROP FUNCTION public.cleanup();", true},
		{"Execute DROP FUNCTION IF EXISTS public.cleanup(integer);", true},
		{"Fixed a crash in DROP FUNCTION parsing", false},
		{"DROP PROCEDURE cleanup();", true},
		{"DROP PROCEDURE IF EXISTS public.cleanup(integer);", true},
		{"Execute `drop procedure cleanup();`", true},
		{"Fixed a crash in DROP PROCEDURE parsing", false},
		{"Improved the cleanup procedure", false},
		{"DROP TYPE public.order_status CASCADE;", true},
		{"Run `DROP TYPE order_status;`", true},
		{"Fixed a crash in DROP TYPE", false},
		{"DROP INDEX users_email_idx;", true},
		{"DROP INDEX IF EXISTS public.users_email_idx;", true},
		{"Execute `DROP INDEX users_email_idx;`", true},
		{"Fixed a crash in DROP INDEX parsing", false},
		{"DROP TRIGGER audit_log;", true},
		{"DROP TRIGGER IF EXISTS audit_log ON users;", true},
		{"Run DROP TRIGGER audit_log;", true},
		{"Execute `drop trigger audit_log on public.users;`", true},
		{"Fixed a crash in DROP TRIGGER parsing", false},
		{"DROP TABLE users;", true},
		{"/* cleanup */ DROP TABLE users;", true},
		{"DROP /* cleanup */ TABLE users;", true},
		{"Run DELETE /* cleanup */ FROM users;", true},
		{"Fixed parsing of DROP /* cleanup */ TABLE users;", false},
		{"Fixed parsing of /* cleanup */ DROP TABLE users;", false},
		{"/* reset */ TRUNCATE TABLE orders;", true},
		{"drop table if exists users;", true},
		{"Execute `DROP TABLE users;`", true},
		{"Fixed a crash in DROP TABLE parsing", false},
		{"DROP VIEW reports;", true},
		{"DROP VIEW IF EXISTS public.reports CASCADE;", true},
		{"Run DROP VIEW reports;", true},
		{"Fixed DROP VIEW parsing", false},
		{"DROP MATERIALIZED VIEW report", true},
		{"Execute DROP MATERIALIZED VIEW IF EXISTS public.report", true},
		{"Fixed a crash in DROP MATERIALIZED VIEW", false},
		{"ALTER TABLE users DROP email;", true},
		{"ALTER TABLE users DROP IF EXISTS email;", true},
		{"Run ALTER TABLE users DROP email;", true},
		{"Removed the email column from the users table", false},
		{"ALTER TABLE users DROP COLUMN email;", true},
		{"alter table users drop column if exists email;", true},
		{"Execute `ALTER TABLE users DROP COLUMN email;`", true},
		{"Run AlTeR TaBlE users DROP COLUMN email before deploying", true},
		{"Execute ALTER TABLE IF EXISTS users DROP COLUMN IF EXISTS email CASCADE;", true},
		{"Fixed a crash in ALTER TABLE parsing", false},
		{"ALTER TABLE users DROP CONSTRAINT users_email_key;", true},
		{"Run ALTER TABLE public.users DROP CONSTRAINT IF EXISTS users_email_key CASCADE", true},
		{"alter table if exists users drop constraint if exists users_email_key restrict;", true},
		{"Execute `ALTER TABLE users DROP CONSTRAINT users_email_key;` before deploying", true},
		{"Fixed a crash in DROP CONSTRAINT parsing", false},
		{"UPDATE users SET active = (SELECT enabled FROM settings WHERE id = 1);", true},
		{"UPDATE users SET active = (SELECT enabled FROM settings WHERE id = 1) WHERE users.id = 2;", false},
		{"UPDATE users SET active = false;", true},
		{"Run UPDATE accounts SET balance = 0", true},
		{"Execute UPDATE public.users SET enabled = false", true},
		{"Fixed a crash in UPDATE statement parsing", false},
		{"UPDATE users SET active = false WHERE id = 1;", false},
		{"DELETE FROM users;", true},
		{"delete from sessions;", true},
		{"Execute `DELETE FROM users;`", true},
		{"Run `DELETE FROM sessions` to clear stale data", true},
		{"DELETE FROM users RETURNING *;", true},
		{"Run DeLeTe FrOm sessions before deploying", true},
		{"Fixed a crash in DELETE FROM parsing", false},
		{"DELETE FROM users WHERE id = 1;", false},
		{"Execute `DELETE FROM users WHERE id = 1;`", false},
		{"TRUNCATE users;", true},
		{"Run TRUNCATE users;", true},
		{"TRUNCATE users, sessions RESTART IDENTITY CASCADE;", true},
		{"Execute `truncate users;` before deploying", true},
		{"Fixed TRUNCATE parsing", false},
		{"TRUNCATE TABLE users;", true},
		{"truncate table users;", true},
		{"TRUNCATE TABLE users RESTART IDENTITY;", true},
		{"Run TrUnCaTe TaBlE users;", true},
		{"Execute `TRUNCATE TABLE users;`", true},
		{"Fixed a crash in TRUNCATE TABLE parsing", false},
		{"TRUNCATE TABLE parsing now handles quoted names", false},
		{"liquibase update", true},
		{"Run `liquibase update` before starting the application", true},
		{"Fixed a crash in `liquibase update`", false},
		{"liquibase rollback --tag=v1", true},
		{"Run liquibase rollback --tag=v1", true},
		{"`liquibase rollback --tag=v1`", true},
		{"Run `liquibase rollback --tag=v1` before deploying", true},
		{"liquibase rollback --tag release-2", true},
		{`liquibase rollback --tag="release 2"`, true},
		{"Fixed a crash in liquibase rollback", false},
		{"dotnet ef database update 0", true},
		{"dotnet ef database update PreviousMigration", true},
		{"Fixed a crash in `dotnet ef database update PreviousMigration`", false},
		{"Run `dotnet ef database update` before starting the application", true},
		{"Fixed a crash in `dotnet ef database update`", false},
		{"Run `alembic upgrade head` before starting the application", true},
		{"Run alembic upgrade head before starting the application", true},
		{"alembic upgrade ae1027a6acf", true},
		{"alembic downgrade base", true},
		{"alembic downgrade -1", true},
		{"Run alembic downgrade -1", true},
		{"Execute alembic downgrade base", true},
		{"Fixed a crash in alembic downgrade", false},
		{"Fixed Alembic configuration", false},
		{"Run all pending migrations before deploying", true},
		{"Apply any outstanding migrations", true},
		{"Fixed handling of all pending migrations", false},
		{"**Run** the database migration before upgrading", true},
		{"<strong>Run</strong> migrations before deploying", true},
		{"Fixed <strong>database migrations</strong>", false},
		{"`Run` the database migration before upgrading", true},
		{"Apply the `migration` before upgrading", true},
		{"[Run](https://example.org) the database migration before upgrading", true},
		{"Fixed [migration](https://example.org) rollback", false},
		{"Fixed `migration` rollback", false},
		{"*Apply* the migration before upgrading", true},
		{"Fixed database migration rollback", false},
		{"Fixed a crash after upgrading", false},
	} {
		t.Run(tc.text, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				content := fmt.Sprintf(`{"items":[{"ids":[0,1],"text":%q,"migration":""}]}`, tc.text)
				json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}}}})
			}))
			defer srv.Close()
			var out, warn bytes.Buffer
			if err := run(append(args, "--ai", "--llm-base-url", srv.URL), &out, &warn); err != nil {
				t.Fatal(err)
			}
			if tc.fallback {
				if !strings.Contains(warn.String(), "warning") || out.String() != offline.String() || strings.Contains(out.String(), tc.text) {
					t.Fatal(out.String(), warn.String())
				}
			} else if warn.Len() != 0 || !strings.Contains(out.String(), tc.text) {
				t.Fatal(out.String(), warn.String())
			}
		})
	}
}

func TestPythonLocksExcludedBeforeDiffLimit(t *testing.T) {
	dir, g := repository(t)
	nested := filepath.Join(dir, "nested")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "pylock.toml"), strings.Repeat("# root-lock\n", 1000))
	write(t, filepath.Join(nested, "pylock.dev.toml"), strings.Repeat("# nested-lock\n", 1000))
	write(t, filepath.Join(dir, "z.py"), "print(42)\n"+strings.Repeat("# padding\n", 1000))
	g("add", "-f", ".")
	g("commit", "-m", "feat: add Python source and locks")

	for _, path := range []string{dir, nested} {
		commits, err := git.Local(path).History(context.Background(), "HEAD^", "HEAD", true)
		if err != nil {
			t.Fatal(err)
		}
		if len(commits) != 1 {
			t.Fatalf("%s: got %d commits, want 1", path, len(commits))
		}
		diff := commits[0].Diff
		for _, excluded := range []string{"pylock.toml", "pylock.dev.toml", "root-lock", "nested-lock"} {
			if strings.Contains(diff, excluded) {
				t.Errorf("%s: diff contains %q", path, excluded)
			}
		}
		if !strings.Contains(diff, "z.py") || !strings.Contains(diff, "+print(42)") {
			t.Errorf("%s: missing Python source change", path)
		}
		if len(diff) != git.DiffLimit {
			t.Errorf("%s: got %d diff bytes, want %d", path, len(diff), git.DiffLimit)
		}
	}
}

func TestAutomaticTagWithEqualDistances(t *testing.T) {
	t.Setenv("GIT_COMMITTER_DATE", "2024-01-01T00:00:00Z")
	dir, g := repository(t)
	g("checkout", "-b", "side")
	g("commit", "--allow-empty", "-m", "feat: side")
	g("tag", "-a", "v1", "-m", "side release")
	g("tag", "a-side", "v1")
	g("tag", "-d", "v1")
	g("checkout", "main")
	t.Setenv("GIT_COMMITTER_DATE", "2024-01-02T00:00:00Z")
	g("commit", "--allow-empty", "-m", "feat: main")
	g("tag", "-a", "v1", "-m", "main release")
	g("tag", "z-main", "v1")
	g("tag", "-d", "v1")
	g("merge", "-m", "merge", "side")

	// Git visits the newer main parent first, despite the tag sort order.
	commits, err := git.Local(dir).History(context.Background(), "", "HEAD", false)
	if err != nil || len(commits) != 2 || commits[0].Subject != "merge" || commits[1].Subject != "feat: side" {
		t.Fatalf("unexpected history %v, error %v", commits, err)
	}
}

func TestOfflineBreakingFences(t *testing.T) {
	dir, g := repository(t)
	g("commit", "--allow-empty", "-m", "docs: show footer", "-m", "```text\nBREAKING CHANGE: example\n```")
	g("commit", "--allow-empty", "-m", "docs: update guide", "-m", "~~~\nBREAKING-CHANGE: example\n~~~", "-m", "BREAKING CHANGE: remove v1")
	var out bytes.Buffer
	if err := run([]string{"generate", "--repo", dir, "--dry-run", "--ai=false"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "### Changed\n\n- show footer (") ||
		!strings.Contains(out.String(), "### Breaking\n\n- update guide — remove v1 (") {
		t.Fatal(out.String())
	}
}

func TestJuliaManifestsExcludedFromLLMRequest(t *testing.T) {
	dir, g := repository(t)
	for _, subdir := range []string{"app", "src"} {
		if err := os.Mkdir(filepath.Join(dir, subdir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(dir, "Manifest.toml"), strings.Repeat("root-julia-marker\n", 1000))
	write(t, filepath.Join(dir, "app", "Manifest-v1.11.toml"), "nested-julia-marker\n")
	write(t, filepath.Join(dir, "src", "main.jl"), "println(:julia_source_marker)\n")
	g("add", "-f", ".")
	g("commit", "-m", "feat: add Julia entry point")

	checkLLMRequest(t, dir,
		[]string{"Manifest.toml", "Manifest-v1.11.toml", "root-julia-marker", "nested-julia-marker"},
		[]string{"src/main.jl", "+println(:julia_source_marker)"})
}

func TestRepositoryAIProxy(t *testing.T) {
	// net/http caches proxy settings on first use.
	if os.Getenv("TEST_REPOSITORY_AI_PROXY") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestRepositoryAIProxy$")
		cmd.Env = append(os.Environ(), "TEST_REPOSITORY_AI_PROXY=1")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, b)
		}
		return
	}

	dir, _ := repository(t)
	var local, proxied atomic.Int32
	const response = `{"choices":[{"message":{"content":"{\"items\":[{\"ids\":[0],\"text\":\"AI rewrite\"}]}"}}]}`
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		local.Add(1)
		if r.Header.Values("Authorization") != nil {
			t.Error("unexpected Authorization")
		}
		io.WriteString(w, response)
	}))
	defer ollama.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		io.WriteString(w, response)
	}))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	t.Setenv("REQUEST_METHOD", "")
	t.Setenv("GITSCRIBE_LLM_API_KEY", "inherited-secret")

	path := filepath.Join(dir, ".gitscribe.yaml")
	args := []string{"generate", "--repo", dir, "--dry-run"}
	generate := func(extra ...string) {
		t.Helper()
		var out, warn bytes.Buffer
		if err := run(append(args, extra...), &out, &warn); err != nil || !strings.Contains(out.String(), "AI rewrite") || warn.Len() != 0 {
			t.Fatal(err, out.String(), warn.String())
		}
	}
	for _, host := range []string{"LOCALHOST", "localhost", "127.0.0.1"} {
		write(t, path, "ai: true\nllm_base_url: "+strings.Replace(ollama.URL, "127.0.0.1", host, 1))
		generate()
	}
	const remote = "http://ai.example.invalid"
	write(t, path, "ai: true\nllm_base_url: "+remote)
	if err := run(args, io.Discard, io.Discard); err == nil {
		t.Fatal("accepted remote AI from YAML")
	}
	if local.Load() != 3 || proxied.Load() != 0 {
		t.Fatalf("local requests %d, proxy requests %d", local.Load(), proxied.Load())
	}
	generate("--ai", "--llm-base-url", remote)
	if proxied.Load() != 1 {
		t.Fatal("trusted remote request did not use proxy")
	}
}
