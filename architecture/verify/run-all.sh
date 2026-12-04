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

# A missing tool must never read as a violation of a rule: stop first, naming it.
step "tools"
bash "${dir}/verify/require-tools.sh" || exit 3

step "ADL lint";             bash "${dir}/verify/lint-adl.sh" || status=1
step "traceability";         bash "${dir}/verify/traceability.sh" || status=1
step "fitness functions on this tree"
# A runtime function reads a deployed cluster, so a pull request run never calls it bare: it runs on its
# healthy recording below, and live in the Integration Test workflow.
for fn in "${dir}"/fitness/*.sh; do
  grep -q '^# Tier: runtime' "${fn}" && continue
  bash "${fn}" || status=1
done
step "runtime functions on their healthy recordings"
for fn in "${dir}"/fitness/*.sh; do
  grep -q '^# Tier: runtime' "${fn}" || continue
  bash "${fn}" "${dir}/healthy/$(basename "${fn}" .sh)" || status=1
done
step "violation fixtures";   bash "${dir}/verify/run-fixtures.sh" || status=1
[ "${status}" -eq 0 ] && echo "architecture: all checks passed" || echo "architecture: FAILED" >&2
exit "${status}"
