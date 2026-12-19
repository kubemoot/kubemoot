#!/usr/bin/env bash
# A pull request changes a describe to describe.fixme.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p pkg
printf "import { describe, it } from 'vitest';\ndescribe('a group', () => {\n  it('stays', () => {});\n});\n" > pkg/a.test.ts
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf "import { describe, it } from 'vitest';\ndescribe.fixme('a group', () => {\n  it('stays', () => {});\n});\n" > pkg/a.test.ts
git_commit "fix: tidy the tests"
