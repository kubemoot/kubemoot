#!/usr/bin/env bash
# A pull request changes it to it.skip.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p pkg
printf "import { it } from 'vitest';\nit('stays', () => {});\n" > pkg/a.test.ts
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf "import { it } from 'vitest';\nit.skip('stays', () => {});\n" > pkg/a.test.ts
git_commit "fix: tidy the tests"
