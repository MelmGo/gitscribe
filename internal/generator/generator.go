package generator

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/MelmGo/gitscribe/internal/config"
	"github.com/MelmGo/gitscribe/internal/git"
	"github.com/MelmGo/gitscribe/internal/llm"
	"github.com/MelmGo/gitscribe/internal/parser"
	"github.com/MelmGo/gitscribe/internal/renderer"
)

var errCredential = errors.New("refusing to output a credential")

// Escaping and template formatting can hide a literal key from the rendered byte check.
func containsCredential(r renderer.Release, format, key string) bool {
	contains := func(fields ...string) bool {
		for _, field := range fields {
			if strings.Contains(field, key) {
				return true
			}
		}
		return false
	}
	if contains(r.Version) {
		return true
	}
	if format == "markdown" {
		for _, n := range r.Notes {
			if contains(n.Text, n.Migration) {
				return true
			}
		}
		return false
	}
	for _, c := range r.Commits {
		if contains(c.SHA, c.Short, c.Author, c.Date, c.Subject, c.Body, c.Type, c.Section, c.Text) {
			return true
		}
	}
	for _, n := range r.Notes {
		if contains(n.Section, n.Text, n.Migration) || contains(n.SHAs...) {
			return true
		}
	}
	return false
}

func Run(ctx context.Context, c config.Config, source git.Source, out, warnings io.Writer) error {
	commits, e := source.History(ctx, c.From, c.To, c.AI && c.Diff)
	if e != nil {
		return e
	}
	changes := parser.Parse(commits, c.Ignore)
	release := renderer.Offline(c.Version, changes)
	key := os.Getenv("GITSCRIBE_LLM_API_KEY")
	if c.AI && len(changes) > 0 {
		client := llm.Client{
			BaseURL: c.BaseURL, Model: c.Model, Lang: c.Lang,
			Key: key, OmitAuthorization: !c.AllowAPIKey,
		}
		notes, err := client.Summarize(ctx, changes)
		if err != nil {
			io.WriteString(warnings, "warning: AI failed, using offline changelog\n")
		} else {
			release.Notes = notes
		}
	}
	for i := range changes {
		changes[i].Diff = ""
	}
	if key != "" && containsCredential(release, c.Format, key) {
		return errCredential
	}
	var old []byte
	if !c.DryRun {
		info, err := os.Lstat(c.Output)
		if err != nil && !os.IsNotExist(err) {
			return errors.New("cannot inspect output")
		}
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return errors.New("refusing to replace a symbolic link at --output")
			}
			if !info.Mode().IsRegular() {
				return errors.New("existing --output path must be a regular file")
			}
			old, e = os.ReadFile(c.Output)
			if e != nil && !os.IsNotExist(e) {
				return errors.New("cannot read output")
			}
		}
	}
	b, e := renderer.Render(release, c.Format, c.Template, old)
	if e != nil {
		return e
	}
	if key != "" && bytes.Contains(b, []byte(key)) {
		return errCredential
	}
	if c.DryRun {
		_, e = out.Write(b)
		return e
	}
	if replace(c.Output, b) != nil {
		return errors.New("cannot replace output")
	}
	return nil
}

func replace(path string, data []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".gitscribe-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if info, err := os.Stat(path); err == nil {
		e = f.Chmod(info.Mode().Perm())
	}
	if e == nil {
		_, e = f.Write(data)
	}
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
