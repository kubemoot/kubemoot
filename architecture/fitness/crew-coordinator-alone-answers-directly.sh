#!/usr/bin/env bash
# Rule: crew-coordinator-alone-answers-directly
# ADL: ASSERT [crew-coordinator-alone-answers-directly] a crew with only a coordinator answers directly: the operator publishes a resume record with no agent entry (an empty JSON array, or only the crew's skills) when the crew has no agent besides the coordinator and never reads a failed list as empty, and the agent-runtime reads that record on the llmExecutor before it enters EVALUATING and, with no agent in it, answers without triage, an evaluation phase or a grace window: from the coordinator's own reasoning when the crew's answer-directly flag is on (the one decision the advisory step shares), else by synthesis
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
  local sync list empty
  sync="$(body "${op}" syncCrewResumes)"
  if grep -qE 'len\(resumes\) == 0 *\{' <<<"${sync}"; then
    awk '/len\(resumes\) == 0 *\{/ {p=1; next} p && /publishEmptyCrew\(/ {ok=1} p && /^\t}/ {exit} END {exit !ok}' <<<"${sync}" ||
      arch_fail "syncCrewResumes returns on no resumes without publishEmptyCrew: the runtime cannot tell an empty crew from an unpublished one"
  else
    arch_fail "syncCrewResumes does not branch on an empty crew (len(resumes) == 0)"
  fi
  empty="$(body "${op}" publishEmptyCrew)"
  grep -qF 'putEmptyCrewRecord(' <<<"${empty}" || arch_fail "publishEmptyCrew does not write the empty record"
  grep -qF 'listCrewSkills(' <<<"${empty}" || arch_fail "publishEmptyCrew does not read the crew's skills: an empty crew would lose its skill catalog"
  grep -qF 'marshalResumePayload(' <<<"$(body "${op}" putEmptyCrewRecord)" || arch_fail "putEmptyCrewRecord does not build the record with marshalResumePayload: it would drop the skills"
  list="$(body "${op}" compileCrewResumes)"
  grep -qE '\) \(\[\]AgentResume, error\)' <<<"$(grep -E 'func .*compileCrewResumes' "${op}")" ||
    arch_fail "compileCrewResumes does not return an error: a failed list would read as an empty crew"
  grep -qE 'return nil, err' <<<"${list}" || arch_fail "compileCrewResumes does not return the list error: a failed list would read as an empty crew"
}

check_runtime() {
  [ -f "${orch}" ] || { arch_fail "${orch} is missing: nothing says how a lone coordinator answers"; return; }
  local edge leave alone shared asked claimed entered
  edge="$(body "${orch}" transitionToEvaluating)"
  [ -n "${edge}" ] || { arch_fail "${orch} has no transitionToEvaluating"; return; }
  grep -qF 'submitLlm(' <<<"${edge}" || arch_fail "transitionToEvaluating does not run the crew lookup on the llmExecutor (submitLlm): it would block the phase checker"
  grep -qF 'Phase.EVALUATING' <<<"${edge}" && arch_fail "transitionToEvaluating sets EVALUATING itself, before it knows the crew"
  grep -qF 'advisoryDispatched.set(false)' <<<"${edge}" || arch_fail "transitionToEvaluating does not release the dispatch when submitLlm throws: the thread would never leave ADVISORY"
  leave="$(body "${orch}" leaveAdvisory)"
  [ -n "${leave}" ] || { arch_fail "${orch} has no leaveAdvisory, the task of the ADVISORY edge"; return; }
  asked="$(grep -nF 'crewHasNoMembers(' <<<"${leave}" | head -n 1 | cut -d: -f1)"
  claimed="$(grep -nF 'claimAdvisory(' <<<"${leave}" | head -n 1 | cut -d: -f1)"
  entered="$(grep -nF 'enterEvaluating(' <<<"${leave}" | head -n 1 | cut -d: -f1)"
  { [ -n "${asked}" ] && [ -n "${claimed}" ] && [ -n "${entered}" ] && [ "${asked}" -lt "${claimed}" ] && [ "${claimed}" -lt "${entered}" ]; } ||
    arch_fail "leaveAdvisory does not ask crewHasNoMembers, then claim the edge (claimAdvisory), before it enters EVALUATING: a stopped or closed thread could be reopened"
  grep -qF 'runCoordinatorAlone(' <<<"${leave}" || arch_fail "leaveAdvisory does not send an empty crew to runCoordinatorAlone"
  alone="$(body "${orch}" runCoordinatorAlone)"
  grep -qF 'answerDirectlyIfChosen(' <<<"${alone}" || arch_fail "the lone coordinator does not answer through answerDirectlyIfChosen, the decision the advisory step shares"
  grep -qF 'transitionToSynthesis(' <<<"${alone}" || arch_fail "the lone coordinator has no synthesis fallback"
  grep -qE 'Phase\.EVALUATING|runTriage|selectViaFallback|isColdStartWaiting|COLD_START_GRACE|preFilterCandidates|resumeSearchClient' <<<"${alone}" &&
    arch_fail "the lone coordinator's path touches triage, the evaluation phase or the grace window"
  shared="$(body "${orch}" answerDirectlyIfChosen)"
  grep -qF 'shouldAnswerDirectly(reasoning, answerDirectlyEnabled)' <<<"${shared}" ||
    arch_fail "answerDirectlyIfChosen does not keep the answer-directly gate"
  grep -qF 'answerDirectlyIfChosen(' <<<"$(body "${orch}" runAdvisoryGeneration)" ||
    arch_fail "the advisory step has its own copy of the direct-answer decision: the two paths would drift"
  grep -qE 'crewHasNoMembers\(String' "${orch}" || arch_fail "${orch} has no crewHasNoMembers(String): the runtime does not read the record"
}

check_operator
check_runtime
arch_done
