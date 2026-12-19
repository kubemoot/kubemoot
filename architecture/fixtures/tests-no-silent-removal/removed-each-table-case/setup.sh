#!/usr/bin/env bash
# A pull request removes an it.each table test, written on one line and across lines.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p pkg
printf "import { it } from 'vitest';\nit('stays', () => {});\nit.each([[1, 2]])('adds %%i', (a, b) => {});\nit.each([\n  [1, 2],\n])('doubles %%i', (a, b) => {});\n" > pkg/a.test.ts
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf "import { it } from 'vitest';\nit('stays', () => {});\n" > pkg/a.test.ts
git_commit "fix: tidy the tests"
