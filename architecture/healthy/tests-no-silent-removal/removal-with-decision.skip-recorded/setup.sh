#!/usr/bin/env bash
# A Go test is skipped and the commit records the decision with a Removes line.
set -euo pipefail
source "$(dirname "$0")/../../../fixtures/git-helper.sh"
git_init "$1"
mkdir -p pkg
printf 'package pkg\n\nimport "testing"\n\nfunc TestKeeps(t *testing.T) {}\n' > pkg/a_test.go
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf 'package pkg\n\nimport "testing"\n\nfunc TestKeeps(t *testing.T) {\n\tt.Skip("later")\n}\n' > pkg/a_test.go
git_commit "fix: park the test

Removes: TestKeeps runs again with the cluster suite"
