#!/usr/bin/env bash
# A pull request deletes a test file and its commit says nothing about it.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p pkg
printf 'package pkg\n\nimport "testing"\n\nfunc TestKeepsTheExport(t *testing.T) {}\n' > pkg/export_test.go
git_commit "chore: base"
git rev-parse HEAD > .arch-base
git rm -q pkg/export_test.go
git_commit "refactor: simplify the package"
