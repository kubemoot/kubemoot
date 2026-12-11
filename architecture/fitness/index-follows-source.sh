#!/usr/bin/env bash
# Rule: index-follows-source
# ADL: NEVER [index-follows-source] the RAGSource controller records an index as built from a spec generation other than the one its indexer Job was built from, which marks a changed source as already indexed: the Job carries the generation it was built from in the kubemoot.ai/source-generation annotation, and the generation the status observes after a run is read from that annotation through jobGeneration, never taken from the RAGSource as it is when the Job's result is read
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
  # (jobGeneration). A Moot, a Crew or another kind has its own status; only a RAGSource's is read, so the line must name a RAGSource.
  while IFS= read -r f; do
    [ -n "${f}" ] || continue
    bad="$(grep -nE '(ragSource|rs|rag)\.Status\.ObservedGeneration *=[^=] *' "${f}" | grep -vE '= *(0|jobGeneration\()' || true)"
    while IFS= read -r line; do
      [ -n "${line}" ] && arch_fail stamps-current-generation "${f}:${line}"
    done <<<"${bad}"
  done <<<"${files}"
  # job-without-generation: the Job the controller builds carries the annotation.
  body="$(awk '/^func \(r \*RAGSourceReconciler\) buildIndexingJob\(/{f=1} f{print} f&&/^}/{exit}' "${controller}")"
  grep -q 'annotationJobGeneration' <<<"${body}" ||
    arch_fail job-without-generation "buildIndexingJob does not set the annotationJobGeneration annotation (kubemoot.ai/source-generation) on the Job"
fi
arch_done
