#!/bin/sh
# Run from the project root with Go and Git installed.
set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
go build -o "$tmp/gitscribe" ./cmd/gitscribe
git init -q -b main "$tmp/repo"
cd "$tmp/repo"
git config user.name Example
git config user.email example@example.invalid
git config commit.gpgsign false
export GIT_AUTHOR_DATE=2025-01-01T00:00:00Z GIT_COMMITTER_DATE=2025-01-01T00:00:00Z
git commit -q --allow-empty -m 'feat: export CSV'
../gitscribe generate --release-version 1.0.0
git tag v1.0.0
git commit -q --allow-empty -m 'fix: quote commas in CSV fields'
../gitscribe generate --release-version 1.0.1
cat CHANGELOG.md
