#!/usr/bin/env bash
# A pull request adds a new Go test function holding t.Skip and a new it.skip to files that stay.
set -euo pipefail
source "$(dirname "$0")/../../../fixtures/git-helper.sh"
git_init "$1"
mkdir -p pkg
printf 'package pkg\n\nimport "testing"\n\nfunc TestKeeps(t *testing.T) {}\n' > pkg/a_test.go
printf "import { it } from 'vitest';\nit('stays', () => {});\n" > pkg/a.test.ts
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf 'package pkg\n\nimport "testing"\n\nfunc TestKeeps(t *testing.T) {}\n\nfunc TestNew(t *testing.T) {\n\tt.Skip("later")\n}\n' > pkg/a_test.go
printf "import { it } from 'vitest';\nit('stays', () => {});\nit.skip('brand new', () => {});\n" > pkg/a.test.ts
git_commit "fix: tidy the tests"
