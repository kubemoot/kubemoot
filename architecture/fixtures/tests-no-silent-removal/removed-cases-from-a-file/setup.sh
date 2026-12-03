#!/usr/bin/env bash
# A pull request removes a Go test, a subtest and a dashboard test from files that stay.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p pkg web
printf 'package pkg\n\nimport "testing"\n\nfunc TestKeeps(t *testing.T) {}\n\nfunc TestDropped(t *testing.T) {}\n' > pkg/a_test.go
printf "import { it } from 'vitest';\nit('exports the memory', () => {});\nit('stays', () => {});\n" > web/a.test.ts
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf 'package pkg\n\nimport "testing"\n\nfunc TestKeeps(t *testing.T) {}\n' > pkg/a_test.go
printf "import { it } from 'vitest';\nit('stays', () => {});\n" > web/a.test.ts
git_commit "fix: tidy the tests"
