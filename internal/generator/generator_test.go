package generator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MelmGo/gitscribe/internal/config"
	"github.com/MelmGo/gitscribe/internal/git"
)

type history []git.Commit

func (h history) History(context.Context, string, string, bool) ([]git.Commit, error) {
	return h, nil
}

func TestEscapedDiffBudget(t *testing.T) {
	t.Setenv("GITSCRIBE_LLM_API_KEY", "")
	commits := history{
		{Short: "abc1234", Subject: "feat: markup", Body: "Keep details", Diff: strings.Repeat("<", 8192)},
		{Short: "def5678", Subject: "fix: parser", Diff: "+ordinary"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []struct{ Content string } }
		var items []json.RawMessage
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 || json.Unmarshal([]byte(req.Messages[1].Content), &items) != nil || len(items) == 0 {
			t.Error("invalid AI request")
			return
		}
		size := 0
		var notes []string
		for i, raw := range items {
			size += len(raw)
			var item struct {
				ID                  int
				Subject, Body, Diff string
			}
			if json.Unmarshal(raw, &item) != nil || item.ID != i {
				t.Error("invalid commit item")
				return
			}
			switch item.Subject {
			case "feat: markup":
				if item.Body != "Keep details" || item.Diff == "" || len(item.Diff) >= 8192 || strings.Trim(item.Diff, "<") != "" {
					t.Error("expected intact body and partial patch")
				}
			case "fix: parser":
				if item.Diff != "+ordinary" {
					t.Error("ordinary patch changed")
				}
			default:
				t.Errorf("unexpected subject %q", item.Subject)
			}
			notes = append(notes, fmt.Sprintf(`{"ids":[%d],"text":"AI %s"}`, i, item.Subject))
		}
		if size > 32000 {
			t.Errorf("serialized items total %d bytes", size)
		}
		content := `{"items":[` + strings.Join(notes, ",") + `]}`
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, content)
	}))
	defer srv.Close()
	cfg := config.Config{AI: true, Diff: true, DryRun: true, Format: "markdown", BaseURL: srv.URL}
	var out, warnings bytes.Buffer
	if err := Run(context.Background(), cfg, commits, &out, &warnings); err != nil {
		t.Fatal(err)
	}
	if warnings.Len() != 0 || !strings.Contains(out.String(), "AI feat: markup") || !strings.Contains(out.String(), "AI fix: parser") {
		t.Fatalf("output %q, warnings %q", out.String(), warnings.String())
	}

	out.Reset()
	commits[0].Body = strings.Repeat("&", 6000)
	if err := Run(context.Background(), cfg, commits, &out, &warnings); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(warnings.String(), "offline") || !strings.Contains(out.String(), "markup") || strings.Contains(out.String(), "AI ") {
		t.Fatal("expected offline fallback for oversized metadata")
	}
}

func TestRunOutput(t *testing.T) {
	t.Setenv("GITSCRIBE_LLM_API_KEY", "")
	const old = "## Previous\r\n\r\n- Original history\r\n"
	for _, tc := range []struct {
		name                   string
		link, dangling, dryRun bool
	}{
		{name: "regular file"},
		{name: "symbolic link", link: true},
		{name: "dangling link", link: true, dangling: true},
		{name: "dry run with link", link: true, dryRun: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			output := filepath.Join(dir, "CHANGELOG.md")
			target := output
			if tc.link {
				target = filepath.Join(dir, "history.md")
			}
			if !tc.dangling {
				if err := os.WriteFile(target, []byte(old), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.link {
				if err := os.Symlink(target, output); err != nil {
					t.Skipf("cannot create symbolic link: %v", err)
				}
			}
			cfg := config.Config{Output: output, Format: "markdown", Version: "Latest", DryRun: tc.dryRun}
			var out, warnings bytes.Buffer
			err := Run(context.Background(), cfg, history{{Subject: "fix: parser"}}, &out, &warnings)
			if tc.link && !tc.dryRun {
				if err == nil || !strings.Contains(err.Error(), "symbolic link") {
					t.Errorf("expected symbolic link error, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if tc.dryRun && (!strings.Contains(out.String(), "Latest") || strings.Contains(out.String(), "Previous")) {
				t.Errorf("unexpected preview %q", out.String())
			}
			if tc.link {
				if got, err := os.Readlink(output); err != nil || got != target {
					t.Errorf("link changed: got %q, %v", got, err)
				}
			}
			if tc.dangling {
				if _, err := os.Lstat(target); !os.IsNotExist(err) {
					t.Errorf("expected missing target, got %v", err)
				}
				return
			}
			got, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if tc.link {
				if string(got) != old {
					t.Errorf("target changed: %q", got)
				}
			} else if !strings.Contains(string(got), "Latest") || !strings.HasSuffix(string(got), old) {
				t.Errorf("unexpected history %q", got)
			}
		})
	}
}

func TestRunRegularTemplate(t *testing.T) {
	t.Setenv("GITSCRIBE_LLM_API_KEY", "")
	path := filepath.Join(t.TempDir(), "release.tmpl")
	if err := os.WriteFile(path, []byte("Release {{.Version}}"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Format: "custom", Template: path, Version: "v1", DryRun: true}
	var stdout, stderr bytes.Buffer
	if err := Run(context.Background(), cfg, history{}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if got := stdout.String(); got != "Release v1" {
		t.Fatalf("unexpected release %q", got)
	}
}

func TestUnavailableLocalAI(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	cfg := config.Config{AI: true, DryRun: true, Format: "markdown", BaseURL: srv.URL}
	commits := history{{Short: "abc1234", Subject: "fix: handle empty input"}}
	var out, warnings bytes.Buffer
	if err := Run(context.Background(), cfg, commits, &out, &warnings); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(warnings.String(), "offline") || !strings.Contains(out.String(), "handle empty input") {
		t.Fatalf("output %q, warnings %q", out.String(), warnings.String())
	}
}
