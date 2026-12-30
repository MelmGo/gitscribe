# GitScribe

GitScribe turns local Git history into a changelog. It runs offline by default. AI rewriting is optional and uses a Chat Completions endpoint.

## Install and try it

Use Go 1.23+ and Git 2.28+ on PATH. From the source checkout run

```sh
go install ./cmd/gitscribe
# Put $(go env GOPATH)/bin on PATH, or build directly
go build -o gitscribe ./cmd/gitscribe
./gitscribe generate --repo /path/to/project --dry-run
```

Run `sh examples/demo.sh` from this checkout for a self-contained, offline example. It creates a temporary repository with fixed dates, writes release 1.0.0, tags it, then prepends 1.0.1. The output shows the CSV quoting fix above the original CSV export feature. The script removes the temporary directory on exit.

## Usage

```sh
gitscribe generate --help
gitscribe generate --from v1.0.0 --to main --release-version 1.1.0
gitscribe generate --ignore '^Merge ,^chore: release' --dry-run
gitscribe generate --format json --output releases.json
gitscribe generate --format custom --template examples/release.tmpl --dry-run
```

The revision range is exclusive at the start and inclusive at the end. Tags, branches and commit IDs work at either end. An omitted start uses the closest reachable tag selected by `git describe --tags` at the selected end. Renamed annotated tags and tags named `HEAD` also mark the start of the range. With no reachable tag the entire reachable history is included, including root commits. A tag at the end produces an empty range. GitScribe uses topological Git log order and adds no wall-clock timestamp.

## Configuration

Explicit CLI values win over environment values, then `.gitscribe.yaml`, then defaults. Boolean flags take `--dry-run=false` syntax. Empty string overrides such as `--ignore=` and `GITSCRIBE_FROM=''` clear inherited values. Empty required fields and invalid booleans produce errors. YAML accepts hyphens or underscores. Quote strings that look like numbers. Unknown fields are rejected.

| Flag | Environment | YAML | Default and meaning |
|---|---|---|---|
| `--repo` | GITSCRIBE_REPO | repo | `.` Git directory |
| `--from` | GITSCRIBE_FROM | from | automatic tag |
| `--to` | GITSCRIBE_TO | to | HEAD |
| `--release-version` | GITSCRIBE_RELEASE_VERSION | release_version | Unreleased |
| `--output` | GITSCRIBE_OUTPUT | output | CHANGELOG.md |
| `--format` | GITSCRIBE_FORMAT | format | markdown, also json or custom |
| `--template` | GITSCRIBE_TEMPLATE | template | empty, required for custom |
| `--dry-run` | GITSCRIBE_DRY_RUN | dry_run | false, print only the new release |
| `--ignore` | GITSCRIBE_IGNORE | ignore | empty, comma-separated Go regexes on subjects or a YAML list |
| `--ai` | GITSCRIBE_AI | ai | false, enable AI rewriting |
| `--lang` | GITSCRIBE_LANG | lang | en, AI language |
| `--include-diff` | GITSCRIBE_INCLUDE_DIFF | include_diff | false, AI patches |
| `--llm-base-url` | GITSCRIBE_LLM_BASE_URL | llm_base_url | https://api.openai.com/v1 |
| `--llm-model` | GITSCRIBE_LLM_MODEL | llm_model | gpt-4o-mini |
| none | GITSCRIBE_LLM_API_KEY | forbidden | unset, optional bearer credential |

For `--ignore`, `GITSCRIBE_IGNORE` and YAML strings, commas separate patterns except inside character classes such as `[,;]` and `[^,]`, inside closed literals such as `\Qrelease, stable\E`, inside counted repetitions such as `{1,3}` and `{2,}` or when escaped as `\,`. Spaces are preserved and empty entries are skipped. Each YAML list item is a separate regex. For example, `--ignore '^Merge ,^release-[0-9]{1,3}$'` is equivalent to `ignore: ['^Merge ', '^release-[0-9]{1,3}$']`.

The optional `.gitscribe.yaml` must point to a regular file. GitScribe rejects named pipes and other special files before opening them, even with `--dry-run`.

GitScribe looks once for the YAML file in the CLI or environment repo directory, otherwise the current directory. A YAML repo value can select the working tree when neither higher level selected one. Relative paths, including output and template, are relative to the calling directory. Review repository configuration and templates before use, particularly file paths, the selected history and patch settings.

GitScribe creates a new file or updates an existing regular file. It rejects directories, named pipes (FIFOs) and other special files without opening them. GitScribe refuses to replace a symbolic link at `--output`, even if its target is missing. To update the target directly, pass its path to `--output`. With `--dry-run`, GitScribe ignores the output path.

```yaml
release_version: "1.1.0"
ignore:
  - '^Merge '
  - '^chore(\(release\))?: release'
lang: ru
include_diff: false
```

## Output and history

GitScribe requests UTF-8 from `git log` so author names, subjects and commit bodies retain their original text regardless of `i18n.logOutputEncoding`.

Markdown uses Keep a Changelog headings. GitScribe matches Conventional Commit types case-insensitively and stores recognized types in lowercase. Features go to Added, fixes to Fixed, docs, chores, refactors, performance and tests to Changed, and remove/revert to Removed. A conventional `!` or a footer marked `BREAKING CHANGE:` or `BREAKING-CHANGE:` takes precedence and goes to Breaking. GitScribe ignores breaking markers inside HTML comments, multiline HTML `<code>` blocks, HTML `<pre>`, `<template>`, `<textarea>`, `<title>`, `<iframe>`, `<xmp>`, `<noembed>`, `<noframes>`, `<script>` or `<style>` blocks, multiline Markdown code spans delimited by matching backtick runs, or Markdown code blocks fenced with backticks or tildes. Other subjects stay in Other. Empty sections are omitted. Merges and releases are included unless ignored.

Offline notes, including those written after an AI failure, append the first nonempty description on a breaking footer line unless it repeats the subject text. For example, `feat: update API` with `BREAKING CHANGE: remove /v1 endpoint` appears as `update API — remove /v1 endpoint` under Breaking.

Version strings, notes and migration steps in new Markdown releases escape HTML comment openers (`<!--` → `&lt;!--`) and opening `<script>`, `<style>`, `<template>`, `<textarea>`, `<title>`, `<iframe>`, `<xmp>`, `<noembed>`, `<noframes>` and `<details>` tags in any letter case, including tags with attributes (`<Style media="screen">` → `&lt;Style media="screen">`) so the text and following releases stay visible. Opening `<div>`, `<section>` and `<article>` tags are escaped only when they have a `hidden` attribute, regardless of case, value or attribute order. For example, `<DIV class="example" HIDDEN>` is escaped and `<section class="hidden">` stays unchanged. JSON and custom templates retain the original text.

Markdown inserts the newest release before the first level-two heading outside YAML front matter, fenced code blocks and HTML comment blocks, preserving the preamble and history verbatim. A heading inside an HTML comment stays in the preamble even when that comment starts on the same line where another comment ends. GitScribe skips an initial block delimited by lines containing only `---` when its contents form a YAML mapping. If the file ends at the closing delimiter or a release heading follows on the next line, GitScribe leaves one blank line between the delimiter and the new release. Markdown horizontal rules around a release heading and bullet list leave the release visible. A leading UTF-8 BOM stays at the start of the file, even when the first release heading follows it immediately. GitScribe recognizes both `##` headings and Setext titles followed immediately by a line of hyphens. Headings may have up to three leading spaces. Four leading spaces mark indented code. Lines starting with `##` inside backtick or tilde fences stay part of the example. If there is no release heading, GitScribe appends the release unless a code fence or HTML comment block remains open at the end of the file. In that case, it inserts the release before the opening marker. JSON is a newest-first array of releases containing `version`, `commits` and `notes`. Each commit has `sha`, `short_sha`, `author`, `date` (author ISO date), `subject`, `body`, `type`, `section` and `text`. Notes carry short SHAs. GitScribe uses Git’s automatic abbreviation length even when `core.abbrev=no` is set, without changing the repository configuration. Patches are never rendered. Use a separate output per format. Each existing entry must be an object with a nonblank string `version`. Older entries may omit `commits` and `notes`. When present, each must be an array. GitScribe preserves additional fields. An empty array (`[]`) is valid. Existing JSON history must use valid UTF-8. GitScribe rejects invalid encoding, `null` and other invalid histories without changing the file.

For custom output, `--template` must point to a regular file, even with `--dry-run`. GitScribe rejects named pipes and other special files before opening them.

Custom output prepends one rendered Go text/template to any existing text. The root contains `.Version`, `.Commits` and `.Notes`. See [the sample](examples/release.tmpl) or use

```gotemplate
## {{.Version}}
{{range .Commits}}- {{.Subject}} ({{.Short}}, {{.Author}}, {{.Date}})
{{end}}
```

Every write adds a release, even for a repeated version. GitScribe renders before replacing the destination via a temporary file in the same directory. Run one writer at a time. Dry runs skip history and file writes.

Before escaping Markdown, GitScribe checks the version, note text and migration steps for a nonempty `GITSCRIBE_LLM_API_KEY`. For JSON and custom templates, it checks every string in the new release before rendering. These checks apply even when AI is disabled. A match stops generation without printing the release or changing the output file.

## Optional AI and credentials

AI follows normal precedence. `--ai=false` overrides both environment and YAML, and `GITSCRIBE_AI=false` overrides YAML. If YAML supplies either the effective AI enablement or the effective endpoint, GitScribe permits only localhost or loopback IP addresses and connects directly without using environment proxies or sending Authorization. For these requests, GitScribe rejects each non-loopback IP before connecting, even if DNS or the hosts file maps `localhost` to it. Trusted external requests still honor environment proxy settings. YAML alone cannot activate the default OpenAI endpoint. Redirects are refused.

For remote requests or API key use, enable AI with `--ai` or `GITSCRIBE_AI=true` and use the default endpoint or set one with `--llm-base-url` or `GITSCRIBE_LLM_BASE_URL`. Supply the key through a secret manager as GITSCRIBE_LLM_API_KEY. Never put it in flags, YAML or URLs. Use HTTPS for remote services. Plain HTTP exposes data in transit.

```sh
# OpenAI-compatible server, key already injected into the environment
gitscribe generate --ai --llm-base-url https://api.openai.com/v1 --llm-model gpt-4o-mini --lang en --dry-run
```

For local Ollama with an installed model, save this in `.gitscribe.yaml` and run `gitscribe generate --dry-run`.

```yaml
ai: true
llm_base_url: http://localhost:11434
llm_model: llama3.2
```

The client appends /v1/chat/completions, accepting a base with or without /v1. Dry-run still contacts the server when AI is enabled. It sends subjects, bodies, categories and batch IDs. With `--include-diff` it sends up to 8 KiB of patch per commit from across the repository, even when running from a subdirectory with `diff.relative=true`. This includes the first commit when it is in range, even with `log.showRoot=false`. GitScribe disables signature verification for both history and patches, even with `log.showSignature=true`. GitScribe overrides `GIT_LITERAL_PATHSPECS=1` for `git show` so exclusion patterns still work. Before applying this limit, GitScribe excludes go.sum, go.work.sum, package-lock.json, .package-lock.json, `pnpm-lock.yaml` and pnpm branch lockfiles (`pnpm-lock.*.yaml`), Conda’s `conda-lock.yml`, Julia’s `Manifest.toml` and `Manifest-v*.toml`, Package.resolved, Cabal’s `cabal.project.freeze`, Bundler’s `gems.locked`, Perl’s `cpanfile.snapshot`, DUB’s `dub.selections.json`, Python’s `pylock.toml` and `pylock.*.toml`, `*.lock`, `*.lockfile` (including Gradle’s `buildscript-gradle.lockfile`), .terraform.lock.hcl and similar files at any directory depth, even when `--repo` points to a subdirectory. Check for sensitive data first. Use `--include-diff=false` to override repository settings.

GitScribe requires valid UTF-8 in the entire AI response body. Invalid bytes trigger a warning on stderr and a successful run with the complete offline changelog.

GitScribe checks the model, system prompt and all commit fields for the configured API key before JSON escaping. A match skips all AI requests, prints a warning to stderr and uses the offline changelog.

GitScribe checks for `DROP DATABASE`, `DROP EXTENSION`, `DROP FUNCTION`, `DROP INDEX`, `DROP OWNED BY` (including `CASCADE` and `RESTRICT`), `DROP PROCEDURE`, `DROP ROLE`, `DROP SCHEMA`, `DROP SEQUENCE`, `DROP TABLE`, `DROP TRIGGER`, `DROP TYPE`, `DROP USER`, `DROP VIEW`, `DROP MATERIALIZED VIEW`, `ALTER TABLE ... DROP COLUMN` (with or without `COLUMN`), `ALTER TABLE ... DROP CONSTRAINT`, `TRUNCATE` (with or without `TABLE`), and simple `DELETE FROM` and `UPDATE ... SET ...` commands without a `WHERE` clause. Matching is case-insensitive. Standalone commands such as `drop database if exists staging;`, `drop extension if exists postgis cascade;`, `DROP FUNCTION IF EXISTS public.cleanup(integer);`, `DROP INDEX IF EXISTS public.users_email_idx;`, `DROP PROCEDURE IF EXISTS public.cleanup(integer);`, `DROP ROLE IF EXISTS reader, writer;`, `drop schema if exists staging cascade;`, `DROP SEQUENCE IF EXISTS public.order_id_seq;`, `drop table if exists users;`, `DROP TRIGGER IF EXISTS audit_log ON users;`, `DROP TYPE public.order_status CASCADE;`, `drop user if exists reader;`, `DROP VIEW IF EXISTS public.reports CASCADE;`, `ALTER TABLE users DROP email;`, `ALTER TABLE users DROP COLUMN IF EXISTS email;`, `ALTER TABLE users DROP CONSTRAINT IF EXISTS users_email_key RESTRICT;`, `TRUNCATE users;`, `DELETE FROM users;` or `UPDATE users SET active = false;` and instructions such as `` Run `DROP SCHEMA public;` ``, `Execute DROP MATERIALIZED VIEW IF EXISTS public.report`, or `` Execute `TRUNCATE TABLE users;` `` trigger a warning on stderr and a complete offline changelog. GitScribe treats block comments before SQL commands and between keywords as whitespace. For example, `/* cleanup */ DROP TABLE users;` and `Run DELETE /* cleanup */ FROM users;` trigger fallback, while `Fixed parsing of DROP /* cleanup */ TABLE users;` is allowed.

For an `UPDATE`, only an outer `WHERE` counts. For example, `UPDATE users SET active = (SELECT enabled FROM settings WHERE id = 1);` triggers fallback because it updates every user.

GitScribe checks each line separated by `<br>`, `<br/>` or `<br />` in any letter case. For example, `Updated API<br>rails db:drop` triggers offline fallback, while `Updated API<br>Fixed a crash in rails db:drop` is preserved.

Requests group up to 40 commits and 32,000 bytes of serialized items. If a single commit exceeds this limit after JSON escaping, GitScribe keeps the subject and body intact and sends as much of the patch as fits, omitting it if necessary. The client retries HTTP 429 and 5xx twice within a 45-second overall deadline. The model groups related changes within a section and rewrites notes. Each ID must occur exactly once. Descriptions such as `Fixed database migration rollback` and `Fixed a crash after upgrading` are allowed. Upgrade commands such as `Before upgrading, delete config.yaml`, `After upgrading, run setup` or `**Run** the database migration before upgrading` in note text invalidate the response even when the migration field is empty. GitScribe rejects `Run all pending migrations before deploying` and `Apply any outstanding migrations` but allows `Fixed handling of all pending migrations`. GitScribe rejects instructions such as `` Run `alembic upgrade head` before starting the application `` but allows `Fixed Alembic configuration`. Standalone commands such as `alembic upgrade ae1027a6acf` and `alembic upgrade +1` trigger offline fallback, while `Fixed a crash in alembic upgrade` is allowed. Alembic rollback commands such as `alembic downgrade base` and `Run alembic downgrade -1` trigger offline fallback, while `Fixed a crash in alembic downgrade` is allowed. For Entity Framework Core, GitScribe rejects standalone `dotnet ef database update` commands and instructions such as `` Run `dotnet ef database update` before starting the application `` but allows `` Fixed a crash in `dotnet ef database update` ``. Standalone rollback commands such as `dotnet ef database update 0` and `dotnet ef database update PreviousMigration` also trigger offline fallback. Rails setup, prepare, drop, purge, reset and rollback commands such as `rails db:setup`, `bin/rails db:setup`, `rails db:prepare`, `bin/rails db:prepare`, `rails db:drop`, `bin/rails db:drop`, `rails db:purge`, `bin/rails db:purge`, `rails db:reset`, `bin/rails db:reset`, `rails db:rollback` and `bin/rails db:rollback STEP=2`, alone or following `Run` or `Execute`, trigger offline fallback. The same rule applies with Bundler, including `Execute bundle exec rails db:setup`, `Execute bundle exec rails db:purge`, `bundle exec rails db:reset` and `Run bundle exec rails db:drop`. GitScribe allows `Fixed a crash in rails db:setup`, `Fixed a crash in rails db:prepare`, `Fixed a crash in rails db:drop`, `Fixed a crash in rails db:purge`, `Fixed a crash in rails db:reset` and `Fixed a crash in rails db:rollback`. For Flask-Migrate, GitScribe rejects standalone `flask db upgrade` and `flask db downgrade` commands and instructions such as `` Run `flask db downgrade` before deploying `` but allows `` Fixed a crash in `flask db downgrade` ``. Django commands such as `python manage.py flush` and `python3 manage.py flush`, with `--no-input`, `--noinput` or no flag, trigger offline fallback when standalone or following `Run` or `Execute`. GitScribe allows `Fixed a crash in python manage.py flush`. Laravel commands such as `php artisan db:wipe` and `Run php artisan db:wipe --force` trigger offline fallback, while `` Fixed a crash in `php artisan db:wipe` `` is allowed. Standalone `flyway clean`, `` Run `flyway clean` before deployment `` and `Execute flyway clean` trigger offline fallback, while `Fixed a crash in flyway clean` is allowed. GitScribe also rejects standalone `liquibase update` and `liquibase rollback --tag=v1` commands and instructions such as `` Run `liquibase update` before starting the application `` but allows `` Fixed a crash in `liquibase update` `` and `Fixed a crash in liquibase rollback`. GitScribe rejects standalone `diesel migration run`, `sqitch deploy`, `goose up`, `dbmate up` and `dbmate migrate` commands and instructions such as `` Run `diesel migration run` before deploying ``, `Run sqitch deploy`, `Run goose up`, `Execute goose up` or `Run dbmate up before deployment` but allows `Fixed a crash in diesel migration run` and `Fixed dbmate configuration`. Standalone rollback commands such as `sqitch revert`, `dbmate down` or `diesel migration revert` and instructions such as `Run goose down` or `` Execute `diesel migration revert` `` trigger offline fallback, while `Fixed a crash in sqitch revert`, `Fixed a crash in goose down` and `Fixed a crash in diesel migration revert` are allowed. GitScribe rejects standalone `drizzle-kit push` and `npx drizzle-kit push` commands and instructions such as `` Run `npx drizzle-kit push` before deploying `` but allows `Fixed a crash in drizzle-kit push`. The same rule applies to `prisma db push` and `npx prisma db push`, including commands with `--force-reset`, `--accept-data-loss`, `--schema schema.prisma` or `--schema=./prisma/schema.prisma`. GitScribe rejects `Run npx prisma db push` but allows `Fixed Prisma configuration`. Command chains starting with a migration command, such as `rails db:drop && rails db:prepare` or `dbmate down; dbmate up`, trigger offline fallback. Standalone commands in Markdown lists such as `- npx prisma db push` and `1. alembic upgrade head` also trigger offline fallback, while `- Fixed a crash in dbmate up` is allowed. The same rule applies to Markdown blockquotes. GitScribe rejects `> alembic upgrade head` but allows `> Fixed a crash in dbmate up`. Standalone commands with a shell prompt, such as `$ alembic upgrade head`, also trigger offline fallback. Inline code is checked too. For example, GitScribe rejects `` `Run` the database migration before upgrading `` but allows `` Fixed `migration` rollback ``. GitScribe also checks visible link text, rejecting `[Run](https://example.org) the database migration before upgrading` while preserving `Fixed [migration](https://example.org) rollback`. GitScribe also checks text with inline HTML tags removed, rejecting `<strong>Run</strong> migrations before deploying` while preserving `Fixed <strong>database migrations</strong>`. GitScribe checks note text before and after decoding HTML entities and treats Unicode whitespace, including nonbreaking spaces, as spaces during validation. Explicit migration markers such as `Migración:` or `Migr&#97;tion:` invalidate the response. Ordinary notes such as `Fixed A &amp; B` retain their original spelling. Migration fields must quote a whole `Migration: ...` line in the associated breaking commit body, outside HTML comments, multiline HTML `<code>` blocks, HTML `<pre>`, `<template>`, `<textarea>`, `<title>`, `<iframe>`, `<xmp>`, `<noembed>`, `<noframes>`, `<script>` or `<style>` blocks, multiline Markdown code spans delimited by matching backtick runs, and Markdown code blocks fenced with backticks or tildes. Code, style, template, textarea, iframe, xmp, noembed, noframes and title tags are case-insensitive and may have attributes. Migration lines inside `<div hidden>`, `<section hidden>`, `<article hidden>`, `<aside hidden>`, `<main hidden>`, `<nav hidden>`, `<table hidden>`, `<thead hidden>`, `<tbody hidden>`, `<tr hidden>`, `<td hidden>`, `<th hidden>`, `<figure hidden>`, `<blockquote hidden>`, `<header hidden>`, `<footer hidden>`, `<p hidden>`, `<ul hidden>`, `<ol hidden>`, `<li hidden>` or `<span hidden>` are also excluded through the matching closing tag or the end of the body. The hidden attribute is case-insensitive and may appear alongside other attributes. Templates and these containers can nest. Migration lines inside a visible container or after its matching closing tag remain eligible. An unclosed code, style, template, textarea, iframe, xmp, noembed, noframes or title block hides the rest of the commit body. LF and CRLF line endings are equivalent for this comparison. Review generated prose for factual accuracy, since structural validation cannot guarantee meaning in every language. Commit metadata exceeding the limit even without a patch, a timeout, HTTP failure, missing coverage or invalid response discards all AI batches and prints a warning to stderr. The complete offline release is then written with normal success status. Configuration, Git and output errors remain fatal.

## Docker and checks

```sh
docker build -t gitscribe .
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/repo:ro" gitscribe generate --dry-run
go fmt ./...
go test ./...
go build ./...
go vet ./...
git diff --check
```

Use a writable mount for file output. Run the Go checks on Linux, macOS and Windows and the Alpine container smoke test on Linux.
