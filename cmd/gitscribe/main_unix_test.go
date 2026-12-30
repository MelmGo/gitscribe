//go:build unix

package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGenerateRejectsConfigFIFO(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, ".gitscribe.yaml")
	if err := exec.Command("mkfifo", fifo).Run(); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "CHANGELOG.md")
	const old = "Previous release\n"
	write(t, output, old)
	for _, flag := range []string{"--dry-run=false", "--dry-run"} {
		t.Run(flag, func(t *testing.T) {
			args := []string{"generate", "--repo", dir, "--output", output, flag}
			done := make(chan error, 1)
			go func() {
				done <- run(args, io.Discard, io.Discard)
			}()
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), ".gitscribe.yaml must be a regular file") {
					t.Fatalf("expected a regular file error for config, got %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("configuration loading blocked on a FIFO without a writer")
			}
			info, err := os.Lstat(fifo)
			if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
				t.Fatalf("expected config FIFO to remain, got %v, %v", info, err)
			}
			if data, err := os.ReadFile(output); err != nil || string(data) != old {
				t.Fatalf("expected unchanged changelog, got %q, %v", data, err)
			}
		})
	}
}
