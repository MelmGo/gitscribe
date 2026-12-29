package config

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MelmGo/gitscribe/internal/git"
	"github.com/MelmGo/gitscribe/internal/parser"
)

func TestPrecedence(t *testing.T) {
	dir := t.TempDir()
	write := func(s string) {
		if e := os.WriteFile(filepath.Join(dir, ".gitscribe.yaml"), []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	load := func(args ...string) Config {
		t.Helper()
		c, e := Load(append([]string{"--repo", dir}, args...), io.Discard)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	if c := load(); c.Version != "Unreleased" || c.AI || c.To != "HEAD" {
		t.Fatal(c)
	}
	write("ai: true\ninclude_diff: true\ndry_run: true\nfrom: tag\nignore: ['abc','x{1,3}']\nllm_model: file\nllm_base_url: http://untrusted.invalid\n")
	t.Setenv("GITSCRIBE_AI", "false")
	if c := load(); c.AI || !c.Diff || !c.DryRun || c.Model != "file" || len(c.Ignore) != 2 {
		t.Fatal(c)
	}
	if _, e := Load([]string{"--repo", dir, "--ai"}, io.Discard); e == nil {
		t.Fatal("trusted file URL")
	}
	t.Setenv("GITSCRIBE_LLM_MODEL", "env")
	t.Setenv("GITSCRIBE_DRY_RUN", "false")
	t.Setenv("GITSCRIBE_FROM", "")
	t.Setenv("GITSCRIBE_LLM_BASE_URL", "http://localhost")
	if c := load("--ai"); !c.AI || c.Model != "env" || c.From != "" || c.DryRun || c.BaseURL != "http://localhost" {
		t.Fatal(c)
	}
	if c := load("--ai=false", "--llm-model=cli", "--include-diff=false", "--ignore=", "--llm-base-url=http://cli"); c.AI || c.Diff || c.Model != "cli" || len(c.Ignore) > 0 || c.BaseURL != "http://cli" {
		t.Fatal(c)
	}
	write("llm_api_key: forbidden-value")
	if _, e := Load([]string{"--repo", dir}, io.Discard); e == nil || strings.Contains(e.Error(), "forbidden-value") {
		t.Fatal("credential accepted or exposed")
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

func TestAIConsent(t *testing.T) {
	dir := t.TempDir()
	args := []string{"--repo", dir}
	load := func(extra ...string) Config {
		t.Helper()
		c, err := Load(append(args, extra...), io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitscribe.yaml"), []byte("ai: false"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITSCRIBE_AI", "true")
	if c := load(); !c.AI || !c.AllowAPIKey {
		t.Fatal(c)
	}
	if load("--ai=false").AI {
		t.Fatal("CLI disable ignored")
	}
	t.Setenv("GITSCRIBE_AI", "invalid")
	if _, err := Load(args, io.Discard); err == nil {
		t.Fatal("invalid AI boolean accepted")
	}
	if !load("--ai").AI {
		t.Fatal("CLI enable ignored")
	}
}

func TestIgnoreSources(t *testing.T) {
	const patterns = "^release[,;] ,^Merge,^fix[^,]+,^release-[0-9]{1,3}$"
	want := []string{"^release[,;] ", "^Merge", "^fix[^,]+", "^release-[0-9]{1,3}$"}
	commits := []git.Commit{
		{Subject: "release, beta"}, {Subject: "release; stable"},
		{Subject: "fix: crash"}, {Subject: "fix, later"},
		{Subject: "Merge branch"}, {Subject: "release-123"},
		{Subject: "release-1234"}, {Subject: "feat: search"},
	}
	for _, tc := range []struct {
		name, yaml, env string
		args            []string
	}{
		{"YAML list", "ignore: ['^release[,;] ', '^Merge', '^fix[^,]+', '^release-[0-9]{1,3}$']", "", nil},
		{"YAML string", "ignore: '" + patterns + "'", "", nil},
		{"env", "ignore: ['^feat']", patterns, nil},
		{"CLI", "ignore: ['^feat']", "^release", []string{"--ignore", patterns}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, ".gitscribe.yaml"), []byte(tc.yaml), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.env != "" {
				t.Setenv("GITSCRIBE_IGNORE", tc.env)
			}
			c, err := Load(append([]string{"--repo", dir}, tc.args...), io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			if len(c.Ignore) != len(want) {
				t.Fatalf("patterns: %v, want %q", c.Ignore, want)
			}
			for i, pattern := range want {
				if c.Ignore[i].String() != pattern {
					t.Fatalf("pattern %d: got %q, want %q", i, c.Ignore[i], pattern)
				}
			}
			got := parser.Parse(commits, c.Ignore)
			if len(got) != 3 || got[0].Subject != "fix, later" || got[1].Subject != "release-1234" || got[2].Subject != "feat: search" {
				t.Fatalf("remaining changes: %+v", got)
			}
		})
	}
}

func TestSplitIgnore(t *testing.T) {
	got := splitIgnore(`^a{2,}$,^b\,c$,^d$`)
	if len(got) != 3 || got[0] != "^a{2,}$" || got[1] != `^b\,c$` || got[2] != "^d$" {
		t.Fatalf("unexpected patterns: %q", got)
	}
}

func TestSplitIgnoreClassBoundaries(t *testing.T) {
	for _, pattern := range []string{"[\\\n,]", `[\],]`, `[] ,]`, `[^],]`, `[[:digit:],]`} {
		got := splitIgnore(pattern + ",next")
		if len(got) != 2 || got[0] != pattern || got[1] != "next" {
			t.Errorf("split %q: got %q", pattern, got)
		}
	}
}

func TestSplitIgnoreQuotedBracket(t *testing.T) {
	got := splitIgnore("a\\Q[\\E,^b[,;]")
	if len(got) != 2 || got[0] != "a\\Q[\\E" || got[1] != "^b[,;]" {
		t.Fatalf("unexpected patterns: %q", got)
	}
}

func TestIgnoreQuotedCommaSources(t *testing.T) {
	const patterns = `^\Qrelease, stable\E$,^Merge`
	commits := []git.Commit{
		{Subject: "release, stable"}, {Subject: "Merge branch"},
		{Subject: "release"}, {Subject: "release, beta"},
	}
	for _, tc := range []struct {
		name, yaml, env string
		args            []string
	}{
		{"CLI", "", "", []string{"--ignore", patterns}},
		{"env", "", patterns, nil},
		{"YAML string", "ignore: '" + patterns + "'", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.yaml != "" {
				if err := os.WriteFile(filepath.Join(dir, ".gitscribe.yaml"), []byte(tc.yaml), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.env != "" {
				t.Setenv("GITSCRIBE_IGNORE", tc.env)
			}
			c, err := Load(append([]string{"--repo", dir}, tc.args...), io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			got := parser.Parse(commits, c.Ignore)
			if len(got) != 2 || got[0].Subject != "release" || got[1].Subject != "release, beta" {
				t.Fatalf("remaining changes: %+v", got)
			}
		})
	}
}

func TestSplitIgnoreUnclosedQuote(t *testing.T) {
	got := splitIgnore(`^\Qrelease,^Merge`)
	if len(got) != 2 || got[0] != `^\Qrelease` || got[1] != "^Merge" {
		t.Fatalf("unexpected patterns: %q", got)
	}
}

func TestSplitIgnoreQuoteBoundaries(t *testing.T) {
	got := splitIgnore(`\Qa,b\E,\Qc,d\E,\Qe,f`)
	if len(got) != 4 || got[0] != `\Qa,b\E` || got[1] != `\Qc,d\E` || got[2] != `\Qe` || got[3] != "f" {
		t.Fatalf("unexpected patterns: %q", got)
	}
}
