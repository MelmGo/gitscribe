package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/MelmGo/gitscribe/internal/config"
	"github.com/MelmGo/gitscribe/internal/generator"
	"github.com/MelmGo/gitscribe/internal/git"
)

func run(args []string, out, stderr io.Writer) error {
	if len(args) == 0 || args[0] != "generate" {
		return errors.New("usage: gitscribe generate [flags]")
	}
	c, e := config.Load(args[1:], stderr)
	if errors.Is(e, flag.ErrHelp) {
		return nil
	}
	if e != nil {
		return e
	}
	return generator.Run(context.Background(), c, git.Local(c.Repo), out, stderr)
}

func main() {
	if e := run(os.Args[1:], os.Stdout, os.Stderr); e != nil {
		fmt.Fprintln(os.Stderr, "gitscribe:", e)
		os.Exit(1)
	}
}
