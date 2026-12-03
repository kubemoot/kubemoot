#!/usr/bin/env bash
# The architecture checks, in order: lint the ADL, trace rules to functions, run the functions on the
# repository, prove each function fires on its violation fixtures. One failing step fails the run, after
# every step has run so one report shows everything.
# Usage: verify/run-all.sh   (ARCH_BASE=<ref> adds the pull request gates; ARCH_REGENERATE=0 skips the
# controller-gen run of generated-matches-types)
set -uo pipefail
dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
status=0
step() { echo "== $*"; }

step "ADL lint";             bash "${dir}/verify/lint-adl.sh" || status=1
step "traceability";         bash "${dir}/verify/traceability.sh" || status=1
step "fitness functions on this tree"
for fn in "${dir}"/fitness/*.sh; do bash "${fn}" || status=1; done
step "violation fixtures";   bash "${dir}/verify/run-fixtures.sh" || status=1
[ "${status}" -eq 0 ] && echo "architecture: all checks passed" || echo "architecture: FAILED" >&2
exit "${status}"
