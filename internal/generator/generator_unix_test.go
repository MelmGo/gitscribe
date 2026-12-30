//go:build unix

package generator

import (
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
