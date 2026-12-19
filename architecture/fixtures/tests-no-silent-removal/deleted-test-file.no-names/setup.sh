#!/usr/bin/env bash
# A pull request deletes a Go test file in which no test name is recognised.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p pkg
printf 'package pkg\n\nvar helper = 1\n' > pkg/helpers_test.go
git_commit "chore: base"
git rev-parse HEAD > .arch-base
git rm -q pkg/helpers_test.go
git_commit "refactor: tidy the package"
