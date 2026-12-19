#!/usr/bin/env bash
# A Go test file is deleted and the commit names the file.
set -euo pipefail
source "$(dirname "$0")/../../../fixtures/git-helper.sh"
git_init "$1"
mkdir -p pkg
printf 'package pkg\n\nimport "testing"\n\nfunc TestKeeps(t *testing.T) {}\n' > pkg/export_test.go
git_commit "chore: base"
git rev-parse HEAD > .arch-base
git rm -q pkg/export_test.go
git_commit "refactor: delete export_test.go"
