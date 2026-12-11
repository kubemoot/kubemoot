#!/usr/bin/env bash
# Rule: index-follows-source
# ADL: NEVER [index-follows-source] the RAGSource controller records an index as built from a spec generation other than the one its indexer Job was built from, which marks a changed source as already indexed: the Job carries the generation it was built from in the kubemoot.ai/source-generation annotation, and the generation the status observes after a run is read from that annotation through jobGeneration, never taken from the RAGSource as it is when the Job's result is read; the one exception is a Job made before the annotation existed, which jobGeneration takes to match the current generation, and that fallback goes once TTLSecondsAfterFinished has removed such Jobs
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep and awk over the operator's controllers.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init index-follows-source "${1:-}"
dir=operator/internal/controller
controller="${dir}/ragsource_controller.go"
files="$(find "${dir}" -maxdepth 1 -name '*.go' ! -name '*_test.go' 2>/dev/null | sort)"
if [ ! -f "${controller}" ]; then
  arch_fail "${controller} is missing, so nothing can be checked"
else
  # stamps-current-generation: no production file sets a status ObservedGeneration to anything but zero or a Job's generation
  # (jobGeneration), whatever the receiver is called. The status of a Moot, a Crew, an Agent or an MCPServer is another thing and is
  # excluded by name. A struct literal ObservedGeneration: is read in the RAGSource files only, and a condition (a line with Type:
  # or metav1.Condition) is excluded.
  while IFS= read -r f; do
    [ -n "${f}" ] || continue
    bad="$(grep -nE 'Status\.ObservedGeneration *=[^=]' "${f}" | grep -vE '= *(0|jobGeneration\()' | grep -vE '(moot|crew|agent|mcpServer)\.Status' || true)"
    case "$(basename "${f}")" in
      *ragsource*) bad="${bad}"$'\n'"$(grep -nE '\bObservedGeneration: ' "${f}" | grep -vE 'Type:|metav1\.Condition|ObservedGeneration: *(0|jobGeneration\()' || true)" ;;
    esac
    while IFS= read -r line; do
      [ -n "${line}" ] && arch_fail stamps-current-generation "${f}:${line}"
    done <<<"${bad}"
  done <<<"${files}"
  # job-without-generation: the Job the controller builds carries the annotation.
  body="$(awk '/^func \(r \*RAGSourceReconciler\) buildIndexingJob\(/{f=1} f{print} f&&/^}/{exit}' "${controller}")"
  grep -vE '^[[:space:]]*//' <<<"${body}" | grep -qE 'Annotations: *map\[string\]string\{[^}]*annotationJobGeneration' ||
    arch_fail job-without-generation "buildIndexingJob does not set the annotationJobGeneration annotation in the Job's Annotations map (kubemoot.ai/source-generation) on the Job"
fi
arch_done
