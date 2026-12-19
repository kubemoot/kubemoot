#!/usr/bin/env bash
# A pull request removes a method of a testify suite.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p pkg
printf 'package pkg\n\nfunc (s *Suite) TestKeeps() {}\n\nfunc (s *Suite) TestDropped() {}\n' > pkg/a_test.go
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf 'package pkg\n\nfunc (s *Suite) TestKeeps() {}\n' > pkg/a_test.go
git_commit "fix: tidy the tests"
