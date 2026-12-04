#!/usr/bin/env bash
# Rule: indexer-failures-back-off
# ADL: NEVER [indexer-failures-back-off] the RAGSource controller creates an indexing job without first consulting the recorded failures (holdForFailureBackoff in holdIndexing), so a failing indexer is retried after a wait that doubles up to a cap and ends early only when the spec or the indexer image changes
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep and awk over the RAGSource controller.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init indexer-failures-back-off "${1:-}"
# Engine: the one place that creates an indexing job is gated by holdIndexing; its body must call holdForFailureBackoff,
# before the build slot is taken, and the backoff must double up to a cap and end early on a changed spec or image.
dir=operator/internal/controller
ctl="${dir}/ragsource_controller.go"
fail_file="${dir}/ragsource_failures.go"
if [ ! -f "${ctl}" ] || [ ! -f "${fail_file}" ]; then
  arch_fail "${ctl} or ${fail_file} is missing, so the retry backoff cannot be checked"
else
  body="$(awk '/^func \(r \*RAGSourceReconciler\) holdIndexing\(/{f=1} f{print} f&&/^}/{exit}' "${ctl}")"
  hold_line="$(grep -n 'holdForFailureBackoff(' <<<"${body}" | head -n 1 | cut -d: -f1)"
  slot_line="$(grep -n 'queueForSlot(' <<<"${body}" | head -n 1 | cut -d: -f1)"
  if [ -z "${hold_line}" ]; then
    arch_fail "holdIndexing does not consult the recorded failures (holdForFailureBackoff), so a failing indexer gets a new job every minute"
  elif [ -n "${slot_line}" ] && [ "${hold_line}" -gt "${slot_line}" ]; then
    arch_fail "holdIndexing takes a build slot before it consults the recorded failures"
  fi
  grep -q 'wait \*= 2' "${fail_file}" || arch_fail "${fail_file} does not double the wait after each failure"
  grep -q 'maxIndexRetryBackoff' "${fail_file}" || arch_fail "${fail_file} has no cap on the wait"
  if ! grep -q 'IndexerImage' "${fail_file}" || ! grep -q 'Generation' "${fail_file}"; then
    arch_fail "${fail_file} does not end the wait when the spec or the indexer image changes"
  fi
fi
arch_done
