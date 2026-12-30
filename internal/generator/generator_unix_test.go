//go:build unix

package generator

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MelmGo/gitscribe/internal/config"
)

func TestRunRejectsFIFO(t *testing.T) {
	t.Setenv("GITSCRIBE_LLM_API_KEY", "")
	output := filepath.Join(t.TempDir(), "CHANGELOG.md")
	if err := exec.Command("mkfifo", output).Run(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Output: output, Format: "markdown", Version: "Latest"}
	done := make(chan error, 1)
	go func() {
		done <- Run(context.Background(), cfg, history{}, io.Discard, io.Discard)
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "regular file") {
			t.Fatalf("expected regular file error, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("generation blocked on a FIFO without a writer")
	}
	info, err := os.Lstat(output)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("FIFO was replaced with %v", info.Mode())
	}
}

func TestRunRejectsTemplateFIFO(t *testing.T) {
	t.Setenv("GITSCRIBE_LLM_API_KEY", "")
	dir := t.TempDir()
	fifo := filepath.Join(dir, "release.tmpl")
	if err := exec.Command("mkfifo", fifo).Run(); err != nil {
		t.Fatal(err)
	}
	for name, dryRun := range map[string]bool{"write": false, "dry-run": true} {
		t.Run(name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "CHANGELOG.md")
			const old = "Previous release\n"
			if err := os.WriteFile(output, []byte(old), 0600); err != nil {
				t.Fatal(err)
			}
			cfg := config.Config{Output: output, Format: "custom", Template: fifo, Version: "Latest", DryRun: dryRun}
			var stdout bytes.Buffer
			done := make(chan error, 1)
			go func() {
				done <- Run(context.Background(), cfg, history{}, &stdout, io.Discard)
			}()
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), "--template") || !strings.Contains(err.Error(), "regular file") {
					t.Fatalf("expected regular template file error, got %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("generation blocked on a template FIFO without a writer")
			}
			if stdout.Len() != 0 {
				t.Fatalf("unexpected release output %q", stdout.String())
			}
			got, err := os.ReadFile(output)
			if err != nil || string(got) != old {
				t.Fatalf("expected unchanged history, got %q, err %v", got, err)
			}
		})
	}
}
