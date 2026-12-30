package config

import (
	"errors"
	"flag"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Repo, From, To, Version, Output, Format, Template, Lang, BaseURL, Model string
	DryRun, AI, Diff, AllowAPIKey                                           bool
	Ignore                                                                  []*regexp.Regexp
}

func Load(args []string, help io.Writer) (Config, error) {
	var c Config
	var ignore string
	f := flag.NewFlagSet("generate", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&c.Repo, "repo", ".", "Git working directory")
	f.StringVar(&c.From, "from", "", "exclusive revision")
	f.StringVar(&c.To, "to", "HEAD", "inclusive revision")
	f.StringVar(&c.Version, "release-version", "Unreleased", "release heading")
	f.StringVar(&c.Output, "output", "CHANGELOG.md", "destination file")
	f.StringVar(&c.Format, "format", "markdown", "markdown, json or custom")
	f.StringVar(&c.Template, "template", "", "template path")
	f.StringVar(&c.Lang, "lang", "en", "AI language")
	f.StringVar(&c.BaseURL, "llm-base-url", "https://api.openai.com/v1", "trusted API base")
	f.StringVar(&c.Model, "llm-model", "gpt-4o-mini", "chat model")
	f.StringVar(&ignore, "ignore", "", "comma-separated subject regexes")
	f.BoolVar(&c.DryRun, "dry-run", false, "print to stdout")
	f.BoolVar(&c.AI, "ai", false, "authorize AI network requests")
	f.BoolVar(&c.Diff, "include-diff", false, "send bounded patches with AI")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			f.SetOutput(help)
			io.WriteString(help, "Usage: gitscribe generate [flags]\n")
			f.PrintDefaults()
			return c, err
		}
		return c, errors.New("invalid flags (see generate --help)")
	}
	if f.NArg() != 0 {
		return c, errors.New("unexpected positional arguments")
	}
	cli := map[string]bool{}
	f.Visit(func(v *flag.Flag) { cli[v.Name] = true })
	env := func(name string) (string, bool) {
		return os.LookupEnv("GITSCRIBE_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_")))
	}
	if v, ok := env("repo"); ok && !cli["repo"] {
		c.Repo = v
	}
	path := filepath.Join(c.Repo, ".gitscribe.yaml")
	var data []byte
	info, err := os.Stat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return c, errors.New(".gitscribe.yaml must be a regular file")
		}
		data, err = os.ReadFile(path)
	}
	if err != nil && !os.IsNotExist(err) {
		return c, errors.New("cannot read .gitscribe.yaml")
	}
	var file map[string]any
	if yaml.Unmarshal(data, &file) != nil {
		return c, errors.New("invalid .gitscribe.yaml")
	}
	var patterns []string
	values := map[string]string{}
	for k, x := range file {
		n := strings.ReplaceAll(k, "_", "-")
		if f.Lookup(n) == nil {
			return c, errors.New("unsupported configuration field")
		}
		if _, ok := values[n]; ok {
			return c, errors.New("duplicate configuration field")
		}
		switch v := x.(type) {
		case string:
			values[n] = v
		case bool:
			if v {
				values[n] = "true"
			} else {
				values[n] = "false"
			}
		case []any:
			if n != "ignore" {
				return c, errors.New("unexpected configuration list")
			}
			var parts []string
			for _, p := range v {
				s, ok := p.(string)
				if !ok {
					return c, errors.New("invalid ignore list")
				}
				parts = append(parts, s)
			}
			patterns = parts
			values[n] = ""
		default:
			return c, errors.New("expected string or boolean configuration value")
		}
	}
	var invalid, yamlURL, yamlAI bool
	f.VisitAll(func(v *flag.Flag) {
		n := v.Name
		if cli[n] {
			return
		}
		s, ok := env(n)
		if !ok {
			s, ok = values[n]
			switch n {
			case "llm-base-url":
				yamlURL = ok
			case "ai":
				yamlAI = ok
			}
		}
		if ok && v.Value.Set(s) != nil {
			invalid = true
		}
	})
	if invalid {
		return c, errors.New("invalid configuration")
	}
	if c.Repo == "" || c.To == "" || c.Output == "" || strings.TrimSpace(c.Version) == "" || strings.ContainsAny(c.Version, "\r\n") {
		return c, errors.New("invalid repo, revision, output or version")
	}
	if c.Format != "markdown" && c.Format != "json" && (c.Format != "custom" || c.Template == "") {
		return c, errors.New("invalid format or missing template")
	}
	if c.AI {
		u, e := url.Parse(c.BaseURL)
		if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") || c.Model == "" || c.Lang == "" {
			return c, errors.New("invalid AI configuration")
		}
		// Repository settings may only initiate keyless loopback requests.
		c.AllowAPIKey = !yamlAI && !yamlURL
		host := u.Hostname()
		if !c.AllowAPIKey && strings.ToLower(host) != "localhost" && !net.ParseIP(host).IsLoopback() {
			return c, errors.New("remote AI requires trusted AI consent and endpoint (use --ai and --llm-base-url)")
		}
	}
	if _, ok := env("ignore"); ok || cli["ignore"] || patterns == nil {
		patterns = splitIgnore(ignore)
	}
	for _, p := range patterns {
		if p != "" {
			r, e := regexp.Compile(p)
			if e != nil {
				return c, errors.New("invalid ignore regex")
			}
			c.Ignore = append(c.Ignore, r)
		}
	}
	return c, nil
}

// A leading ] is literal after [ or [^. Escapes and POSIX classes such as
// [:digit:] can also contain ] without closing the surrounding class.
const ignoreClass = `\[\^?\]?(?:\\(?s:.)|\[:\^?[a-z]+:\]|[^\\\]])*\]`

// Without a closing \E, stop at the next unescaped separator.
const ignoreQuote = `\\Q(?:[^,\\]|\\[^E])*`

// Consume escapes, character classes and counted repetitions before separators.
var ignoreToken = regexp.MustCompile(ignoreQuote + `|\\.|` + ignoreClass + `|\{[0-9]+,[0-9]*\}|,`)

func splitIgnore(s string) []string {
	var patterns []string
	// Avoid scanning the remaining list for every unclosed \Q.
	lastEnd := strings.LastIndex(s, `\E`)
	start := 0
	for pos := 0; pos < len(s); {
		token := ignoreToken.FindStringIndex(s[pos:])
		if token == nil {
			break
		}
		i := pos + token[0]
		pos += token[1]
		if s[i] == ',' {
			patterns = append(patterns, s[start:i])
			start = pos
		} else if i < lastEnd && strings.HasPrefix(s[i:], `\Q`) {
			// Go treats everything through the first \E as literal, including commas.
			pos = i + strings.Index(s[i:], `\E`) + 2
		}
	}
	return append(patterns, s[start:])
}
