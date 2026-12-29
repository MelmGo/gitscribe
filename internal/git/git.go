package git

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
)

type Commit struct {
	SHA     string `json:"sha"`
	Short   string `json:"short_sha"`
	Author  string `json:"author"`
	Date    string `json:"date"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
	Diff    string `json:"-"`
}

type Source interface {
	History(context.Context, string, string, bool) ([]Commit, error)
}

type Local string

func (l Local) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", string(l), "-c", "core.fsmonitor=false"}, args...)...)
	for _, s := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(s), "GITSCRIBE_") {
			cmd.Env = append(cmd.Env, s)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=")
	return cmd
}

func (l Local) History(ctx context.Context, from, to string, diff bool) ([]Commit, error) {
	resolve := func(ref string) (string, error) {
		b, e := l.command(ctx, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}").Output()
		if e != nil {
			return "", errors.New("cannot resolve Git revision")
		}
		return strings.TrimSpace(string(b)), nil
	}
	end, e := resolve(to)
	if e != nil {
		return nil, e
	}
	if from == "" {
		b, err := l.command(ctx, "describe", "--tags", "--abbrev=0", end).Output()
		if err == nil {
			from = "refs/tags/" + strings.TrimSpace(string(b))
		} else if l.command(ctx, "cat-file", "-e", end).Run() != nil {
			return nil, errors.New("cannot inspect history")
		}
	}
	span := end
	if from != "" {
		start, e := resolve(from)
		if e != nil {
			return nil, e
		}
		span = start + ".." + end
	}
	b, e := l.command(ctx, "-c", "core.abbrev=auto", "log", "--encoding=UTF-8", "--topo-order", "--no-show-signature", "--no-notes", "-z", "--format=%H%x00%h%x00%an%x00%aI%x00%s%x00%b", span, "--").Output()
	if e != nil {
		return nil, errors.New("cannot read Git log")
	}
	var commits []Commit
	for len(b) > 0 {
		var fields [6]string
		for i := range fields {
			p, rest, ok := bytes.Cut(b, []byte{0})
			if !ok {
				return nil, errors.New("invalid Git log")
			}
			fields[i] = string(p)
			b = rest
		}
		c := Commit{SHA: fields[0], Short: fields[1], Author: fields[2], Date: fields[3], Subject: fields[4], Body: fields[5]}
		if diff {
			c.Diff, e = l.patch(ctx, c.SHA)
			if e != nil {
				return nil, e
			}
		}
		commits = append(commits, c)
	}
	return commits, nil
}

const DiffLimit = 8192

func (l Local) patch(ctx context.Context, sha string) (string, error) {
	args := []string{"--no-literal-pathspecs", "show", "--no-show-signature", "--root", "--no-relative", "--format=", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", sha, "--"}
	for _, name := range []string{"*.lock", "*.lockb", "go.sum", "go.work.sum", "package-lock.json", ".package-lock.json", "npm-shrinkwrap.json", "pnpm-lock.yaml", "packages.lock.json", "*.lock.json", "*.lock.yaml", "bun.lockb", "yarn.lock", "Cargo.lock", "Gemfile.lock", "gems.locked", "composer.lock", "poetry.lock", "Pipfile.lock", "pylock.toml", "pylock.*.toml", "*.lockfile", ".terraform.lock.hcl", "Package.resolved", "cabal.project.freeze"} {
		args = append(args, ":(top,exclude,glob,icase)**/"+name)
	}
	cmd := l.command(ctx, args...)
	out, e := cmd.StdoutPipe()
	if e != nil {
		return "", e
	}
	if e = cmd.Start(); e != nil {
		return "", e
	}
	b, e := io.ReadAll(io.LimitReader(out, DiffLimit+1))
	out.Close()
	err := cmd.Wait()
	if e != nil || err != nil && len(b) <= DiffLimit {
		return "", errors.New("cannot read patch")
	}
	return string(b[:min(len(b), DiffLimit)]), nil
}
