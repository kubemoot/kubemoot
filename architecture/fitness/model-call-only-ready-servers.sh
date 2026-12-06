#!/usr/bin/env bash
# Rule: model-call-only-ready-servers
# ADL: NEVER [model-call-only-ready-servers] a model call chooses a model that only a server which is not ready has: the crew's published candidates list every model of the catalog, ready or not, so when readiness is known a ranking is limited to the models a ready server has now, and when no server state can be read readiness is unknown, nothing is filtered and the call goes to the bound server (ChatService.rankPhase and the scored ModelCandidates.rank both apply Ranking.onlyAvailable, and the tier of candidates is never taken from unavailable ones), and a need whose ideal model is not served degrades to the best ready model, refusing with no_model_available only when no ready server has any
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: a small script (sed and awk over the sources).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init model-call-only-ready-servers "${1:-}"
svc=agent-runtime/src/main/java/ai/kubemoot/agent/chat/ChatService.java
cand=agent-runtime/src/main/java/ai/kubemoot/agent/modelserver/ModelCandidates.java
# body <file> <name>: every method of the name (its overloads), each from its signature line to the line that closes at its indent.
body() { awk -v n="$2" '$0 ~ "^    (private |static |public )*[A-Za-z<>.\\[\\]]+ " n "\\(" {p=1} p {print} p && /^    }/ {p=0}' "$1"; }

if [ ! -f "${svc}" ] || [ ! -f "${cand}" ]; then
  arch_fail "${svc} or ${cand} is missing: nothing says which models a call may choose"
else
  # Every path that takes a model from the published candidates (triage, the planned call, mulling,
  # the coordinator's answer, fact-check, synthesis) goes through rankPhase: the candidate policy's
  # rankings are only ever handed to it as an argument, never called anywhere else.
  while IFS= read -r hit; do
    [ -n "${hit}" ] && arch_fail "${svc}:${hit}: a ranking is taken from the candidate policy outside rankPhase, so it may name a model no ready server has"
  done < <(grep -nE 'candidatePolicy\.(mulling|triage)Ranking\(' "${svc}" | grep -vE '^[0-9]+:[[:space:]]*(//|\*)')
  while IFS= read -r n; do
    [ -n "${n}" ] || continue
    sed -n "$((n > 1 ? n - 1 : 1)),${n}p" "${svc}" | grep -qF 'rankPhase(' ||
      arch_fail "${svc}:${n}: the candidate policy's ranking is not passed to rankPhase"
  done < <(grep -nE 'candidatePolicy::(mulling|triage)Ranking' "${svc}" | cut -d: -f1)
  # rankPhase limits what the phase's ranking returns to what a ready server has, in the same statement.
  awk '/phase\.rank\(/ {p=1; n=0} p {print; n++} p && n >= 3 {p=0}' <<<"$(body "${svc}" rankPhase)" | grep -qF 'onlyAvailable(' ||
    arch_fail "ChatService.rankPhase does not limit the ranking to the models a ready server has (Ranking.onlyAvailable)"
  # With no server state, readiness is unknown: rankPhase filters nothing then, and the feasibility check refuses nothing.
  grep -qF 'states.isEmpty()' <<<"$(body "${svc}" rankPhase)" ||
    arch_fail "ChatService.rankPhase does not keep an unknown readiness (no server state) unfiltered"
  grep -qF 'states.isEmpty()' "placement-core/src/main/java/ai/kubemoot/agent/modelserver/PlacementFeasibility.java" ||
    arch_fail "PlacementFeasibility refuses on no server state: readiness is unknown, not 'no ready server'"
  # The scored ranking is limited too, and its tier is never taken from candidates that are not available.
  grep -qF 'onlyAvailable(scoring.available()' "${cand}" ||
    arch_fail "ModelCandidates.rank with a scoring does not limit its ranking to the available models"
  grep -qE 'available\.isEmpty\(\) \? ranked' "${cand}" &&
    arch_fail "ModelCandidates takes the tier from every candidate when none is available: a model no ready server has would lead the call"
fi
arch_done
