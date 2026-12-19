#!/usr/bin/env bash
# A pull request comments a TypeScript test out.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p pkg
printf "import { it } from 'vitest';\nit('stays', () => {});\nit('is parked', () => {});\n" > pkg/a.test.ts
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf "import { it } from 'vitest';\nit('stays', () => {});\n// it('is parked', () => {});\n" > pkg/a.test.ts
git_commit "fix: tidy the tests"
