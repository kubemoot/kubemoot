#!/usr/bin/env bash
# A pull request adds new test files that hold a Go t.Skip and a TypeScript it.skip.
set -euo pipefail
source "$(dirname "$0")/../../../fixtures/git-helper.sh"
git_init "$1"
mkdir -p pkg
printf 'package pkg\n\nimport "testing"\n\nfunc TestKeeps(t *testing.T) {}\n' > pkg/a_test.go
printf '' > /dev/null
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf 'package pkg\n\nimport "testing"\n\nfunc TestNew(t *testing.T) {\n\tt.Skip("later")\n}\n' > pkg/b_test.go
printf "import { it } from 'vitest';\nit.skip('brand new', () => {});\n" > pkg/b.test.ts
git_commit "fix: tidy the tests"
