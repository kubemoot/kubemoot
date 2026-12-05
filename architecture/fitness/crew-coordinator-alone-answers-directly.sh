#!/usr/bin/env bash
# Rule: crew-coordinator-alone-answers-directly
# ADL: ASSERT [crew-coordinator-alone-answers-directly] a crew with only a coordinator answers directly: the operator publishes an empty resume record (an empty JSON array) when the crew has no agent besides the coordinator and never reads a failed list as empty, and the agent-runtime reads that record before it enters EVALUATING and, with no agent in it, answers from the coordinator's own reasoning without triage, an evaluation phase or a grace window
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: a small script (awk over the sources).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init crew-coordinator-alone-answers-directly "${1:-}"
op=operator/internal/controller/resume_sync.go
orch=agent-runtime/src/main/java/ai/kubemoot/agent/nats/DiscussionOrchestrator.java
# body <file> <name>: a function or method, from its signature line to the first line that closes at its indent.
body() { awk -v n="$2" '$0 ~ "^(func (\\([^)]*\\) )?|    (private |static |public )*[A-Za-z<>\\[\\]]+ )" n "\\(" {p=1} p {print} p && /^(}|    })/ {exit}' "$1"; }

check_operator() {
  [ -f "${op}" ] || { arch_fail "${op} is missing: nothing says what the operator publishes for an empty crew"; return; }
  grep -qE 'emptyCrewRecord *= *"\[\]"' "${op}" || arch_fail "${op} has no emptyCrewRecord of \"[]\": the empty crew publishes no record the runtime can read"
  local sync list
  sync="$(body "${op}" syncCrewResumes)"
  if grep -qE 'len\(resumes\) == 0 *\{' <<<"${sync}"; then
    awk '/len\(resumes\) == 0 *\{/ {p=1; next} p && /publishEmptyCrew\(/ {ok=1} p && /^\t}/ {exit} END {exit !ok}' <<<"${sync}" ||
      arch_fail "syncCrewResumes returns on no resumes without publishEmptyCrew: the runtime cannot tell an empty crew from an unpublished one"
  else
    arch_fail "syncCrewResumes does not branch on an empty crew (len(resumes) == 0)"
  fi
  list="$(body "${op}" compileCrewResumes)"
  grep -qE '\) \(\[\]AgentResume, error\)' <<<"$(grep -E 'func .*compileCrewResumes' "${op}")" ||
    arch_fail "compileCrewResumes does not return an error: a failed list would read as an empty crew"
  grep -qE 'return nil, err' <<<"${list}" || arch_fail "compileCrewResumes does not return the list error: a failed list would read as an empty crew"
}

check_runtime() {
  [ -f "${orch}" ] || { arch_fail "${orch} is missing: nothing says how a lone coordinator answers"; return; }
  local edge alone asked evaluating
  edge="$(body "${orch}" transitionToEvaluating)"
  [ -n "${edge}" ] || { arch_fail "${orch} has no transitionToEvaluating"; return; }
  asked="$(grep -nF 'crewHasNoMembers(' <<<"${edge}" | head -n 1 | cut -d: -f1)"
  evaluating="$(grep -nF 'Phase.EVALUATING' <<<"${edge}" | head -n 1 | cut -d: -f1)"
  { [ -n "${asked}" ] && [ -n "${evaluating}" ] && [ "${asked}" -lt "${evaluating}" ]; } ||
    arch_fail "transitionToEvaluating does not ask crewHasNoMembers before it enters EVALUATING"
  grep -qF 'transitionToCoordinatorAlone(' <<<"${edge}" || arch_fail "transitionToEvaluating does not send an empty crew to transitionToCoordinatorAlone"
  alone="$(body "${orch}" transitionToCoordinatorAlone)$(body "${orch}" runCoordinatorAlone)"
  grep -qF 'answerDirectly(' <<<"${alone}" || arch_fail "the lone coordinator does not answer through answerDirectly"
  grep -qE 'Phase\.EVALUATING|runTriage|selectViaFallback|isColdStartWaiting|COLD_START_GRACE|preFilterCandidates|resumeSearchClient' <<<"${alone}" &&
    arch_fail "the lone coordinator's path touches triage, the evaluation phase or the grace window"
  grep -qE 'crewHasNoMembers\(String' "${orch}" || arch_fail "${orch} has no crewHasNoMembers(String): the runtime does not read the record"
}

check_operator
check_runtime
arch_done
