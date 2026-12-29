package generator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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
