#!/usr/bin/env bash
# A fixture is applied with the operator's own client instead of the fixture identity's.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
printf 'func (r *R) run() error {\n\treturn applyFixture(ctx, r, sandbox, m)\n}\n' >> internal/controller/fitness_setup.go
