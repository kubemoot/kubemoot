#!/usr/bin/env bash
# Rule: model-call-only-ready-servers
# ADL: NEVER [model-call-only-ready-servers] a model call chooses a model that only a server which is not ready has: the crew's published candidates list every model of the catalog, ready or not, so a ranking is limited to the models a ready server has now (ChatService.rankPhase and the scored ModelCandidates.rank both apply Ranking.onlyAvailable, and the tier of candidates is never taken from unavailable ones), and a need whose ideal model is not served degrades to the best ready model, refusing with no_model_available only when no ready server has any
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
  grep -qF 'onlyAvailable(' <<<"$(body "${svc}" rankPhase)" ||
    arch_fail "ChatService.rankPhase does not limit the ranking to the models a ready server has (Ranking.onlyAvailable)"
  grep -qF 'onlyAvailable(scoring.available()' "${cand}" ||
    arch_fail "ModelCandidates.rank with a scoring does not limit its ranking to the available models"
  grep -qE 'available\.isEmpty\(\) \? ranked' "${cand}" &&
    arch_fail "ModelCandidates takes the tier from every candidate when none is available: a model no ready server has would lead the call"
fi
arch_done
