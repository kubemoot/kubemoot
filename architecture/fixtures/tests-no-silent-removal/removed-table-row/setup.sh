#!/usr/bin/env bash
# A pull request removes one row from a table-driven Go test.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
printf 'package pkg\n\nvar cases = []struct{ name string }{\n\t{name: "exports the person scope"},\n\t{name: "stays"},\n}\n' > a_test.go
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf 'package pkg\n\nvar cases = []struct{ name string }{\n\t{name: "stays"},\n}\n' > a_test.go
git_commit "fix: tidy the table"
