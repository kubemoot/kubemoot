#!/usr/bin/env bash
# A pull request adds a subtest that skips inside an existing Test function.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p pkg
printf 'package pkg\n\nimport "testing"\n\nfunc TestKeeps(t *testing.T) {}\n' > pkg/a_test.go
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf 'package pkg\n\nimport "testing"\n\nfunc TestKeeps(t *testing.T) {\n\tt.Run("a new part", func(t *testing.T) {\n\t\tt.Skip("later")\n\t})\n}\n' > pkg/a_test.go
git_commit "fix: tidy the tests"
