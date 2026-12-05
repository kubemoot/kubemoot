#!/usr/bin/env bash
# Rule: grok-e2e-staging-only
# ADL: ASSERT [grok-e2e-staging-only] test/e2e/grok-build.sh carries a "# tier: long" line among its first ten lines, a job of staging.yaml gated on inputs.crew_smoke runs it, and no other workflow or script under .github names it
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init grok-e2e-staging-only "${1:-}"
# Engine: head, awk and grep. The tier marker is read the way run-shell-tests.sh reads it. A job of
# staging.yaml is a two-space-indented key under jobs:; the awk pass prints "gated" for the job whose
# own lines (comments aside) run the script and whose if: names inputs.crew_smoke, and "ungated" for
# one that runs it without that gate.
test_file="test/e2e/grok-build.sh"
staging=".github/workflows/staging.yaml"
if [ ! -f "${test_file}" ]; then
  arch_fail "${test_file} does not exist"
else
  head -n 10 "${test_file}" | grep -qE '^# tier: *long\b' ||
    arch_fail "${test_file} has no '# tier: long' line among its first ten lines, so a tier run would treat it as short"
fi
if [ ! -f "${staging}" ]; then
  arch_fail "${staging} does not exist, so nothing runs ${test_file}"
else
  runs="$(awk '
    function flush() { if (job != "" && runs) print (gated ? "gated " : "ungated ") job; }
    /^jobs:/ { injobs = 1; next }
    !injobs { next }
    /^[[:space:]]*#/ { next }
    /^  [A-Za-z0-9_-]+:[[:space:]]*$/ { flush(); job = $1; sub(/:$/, "", job); runs = 0; gated = 0; next }
    /^    if:.*inputs\.crew_smoke/ { gated = 1 }
    /test\/e2e\/grok-build\.sh/ { runs = 1 }
    END { flush() }' "${staging}")"
  [ -n "${runs}" ] || arch_fail "no job of ${staging} runs ${test_file}"
  while IFS= read -r line; do
    [ "${line%% *}" != ungated ] || arch_fail "job ${line#* } of ${staging} runs ${test_file} without 'if: inputs.crew_smoke', so a run with the crew smoke off would still run it"
  done <<<"${runs}"
fi
while IFS= read -r f; do
  [ "${f}" != "./${staging}" ] || continue
  arch_fail "${f#./} names ${test_file}; only ${staging} may run it (a short job would put a cluster test in the Short CI)"
done < <(grep -rlE 'test/e2e/grok-build\.sh' .github 2>/dev/null | sed 's#^#./#' | LC_ALL=C sort)
arch_done
