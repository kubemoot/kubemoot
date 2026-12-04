#!/usr/bin/env bash
# Rule: indexer-reports-its-reason
# ADL: ASSERT [indexer-reports-its-reason] the indexer writes why it failed, the root cause, to its termination log before it exits, and the operator's indexing container reads its termination message from that file with the log tail only as a fallback, so the recorded reason is the cause and not the JVM's exit output
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep over the indexer and the RAGSource controller.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init indexer-reports-its-reason "${1:-}"
# Engine: grep. The indexer's main must write the reason to the termination log; the indexing container must use the
# log fallback policy; a tree missing either file fails.
app="$(find indexer/src/main -name 'IndexerApplication.java' 2>/dev/null | head -n 1)"
reason="$(find indexer/src/main -name 'TerminationReason.java' 2>/dev/null | head -n 1)"
ctl=operator/internal/controller/ragsource_controller.go
if [ -z "${app}" ] || [ -z "${reason}" ]; then
  arch_fail "the indexer has no IndexerApplication and TerminationReason, so it does not write its reason where Kubernetes reads it"
else
  grep -q 'TerminationReason.write(' "${app}" || arch_fail "${app} does not write the failure reason to the termination log"
  grep -q '/dev/termination-log' "${reason}" || arch_fail "${reason} does not write to /dev/termination-log"
fi
if [ ! -f "${ctl}" ] || ! grep -q 'TerminationMessageFallbackToLogsOnError' "${ctl}"; then
  arch_fail "${ctl} does not read the indexer's termination message with the log tail as a fallback"
fi
arch_done
