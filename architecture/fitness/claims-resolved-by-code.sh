#!/usr/bin/env bash
# Rule: claims-resolved-by-code
# ADL: ASSERT [claims-resolved-by-code] when a crew turns claims on (spec.claims.sourced), every ref of every claim in a finding is resolved by code before the review and the synthesis read it: SourcedClaims.read, with no model, is the one reading point, called by the coordinator's and the agents' thread formatting through one shared ClaimsWiring, and it marks a claim with no ref, or with a ref that is not the key of a stored result the same agent produced in the same thread or the label of a document that agent was given, as unsupported; an unresolved claim is marked, never dropped and never repaired, no other production code reads a claim, and with the switch off nothing changes (the operator sets the variable only when the Crew asks, the sidecar publishes no claim or ref, and the readers return every text as sent)
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep and awk over the agent runtime, operator and sidecar sources (no ArchUnit: a second build for a handful of anchors).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init claims-resolved-by-code "${1:-}"
nats="agent-runtime/src/main/java/ai/kubemoot/agent/nats"
check="${nats}/SourcedClaims.java"
reading="${nats}/ClaimsReading.java"
coordinator="${nats}/DiscussionOrchestrator.java"
agent="${nats}/DiscussionSubscriber.java"
env=operator/internal/controller/agent_controller.go
sidecar="agent-sidecar/internal/bus/turnrun.go"
for f in "${check}" "${reading}" "${coordinator}" "${agent}" "${env}" "${sidecar}"; do
  [ -f "${f}" ] || arch_fail "${f} is missing, so nothing can be checked"
done
[ "${FAILURES}" -eq 0 ] || arch_done
# has <file> [-E] <pattern>: a non-comment line of the file matches, so a word in a comment never counts. The file is read whole first,
# so grep -q ending early cannot break a pipe under pipefail.
has() {
  local body mode=-e
  body="$(grep -vE '^[[:space:]]*(//|\*|/\*)' "$1")"
  shift
  if [ "$1" = -E ]; then mode=-E; shift; fi
  grep -q "${mode}" "$1" <<<"${body}"
}
# 1. The check is deterministic code that marks and never drops: no model, no filter on the claims.
has "${check}" -E 'ChatService|ChatModel|langchain4j|simpleLlmCall' && arch_fail "${check} calls a model: a claim is checked by code alone"
has "${check}" -E '\.removeIf\(|\.filter\(|\.skip\(|\.limit\(' && arch_fail "${check} filters its claims: an unresolved claim is marked, never dropped"
has "${check}" 'UNSUPPORTED' || arch_fail "${check} no longer marks a claim UNSUPPORTED"
has "${check}" 'sources.producedKey(' || arch_fail "${check} no longer asks whether the agent produced a key"
has "${check}" 'sources.givenLabel(' || arch_fail "${check} no longer asks whether the agent was given a document label"
# 2. Both readers go through the one check: the coordinator for the synthesis and the agents for a review.
for f in "${coordinator}" "${agent}"; do
  has "${f}" 'claimsWiring.reading().of(' || arch_fail "${f} does not read a thread through the claims reading"
  has "${f}" 'claimsOfThread.read(msg.agentName' || arch_fail "${f} formats a message without the claims reading"
done
has "${reading}" 'SourcedClaims.read(' || arch_fail "${reading} does not read through SourcedClaims.read"
# 2b. One shared wiring, no second copy: the reading is built from the operator's switch in ClaimsWiring alone.
wiring="${nats}/ClaimsWiring.java"
if [ ! -f "${wiring}" ]; then
  arch_fail "${wiring} is missing: the coordinator and the agents must read claims through one shared wiring"
else
  has "${wiring}" 'ClaimsReading.fromConfig(' || arch_fail "${wiring} no longer builds the reading from the operator's switch"
fi
copies="$(arch_scan 'ClaimsReading\.fromConfig\(' "^\./${nats}/(ClaimsWiring|ClaimsReading)\.java:" drop '*.java' | grep '^\./agent-runtime/' || true)"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "builds a claims reading outside the shared ClaimsWiring: ${line}"
done <<<"${copies}"
# 3. Off changes nothing: the reading is the identity, the prompt gains no text, the operator sets the variable only when the Crew asks,
#    and the sidecar publishes no claim or ref.
has "${reading}" -E 'if \(!on\) \{' || arch_fail "${reading} no longer returns the identity reader when the switch is off"
has "${reading}" -E 'return on \? [A-Za-z]+\(\) : ""' || arch_fail "${reading} adds prompt text when the switch is off"
has "${env}" -E 'crew == nil \|\| crew\.Spec\.Claims == nil \|\| !crew\.Spec\.Claims\.Sourced' || arch_fail "${env} sets the claims variable without the Crew asking"
has "${sidecar}" -E 'if !claimsSourced \{' || arch_fail "${sidecar} does not guard the claims with the Crew's switch"
has "${sidecar}" 'WithoutClaims(' || arch_fail "${sidecar} publishes a harness's claims and refs whatever the Crew asked"
# 4. No other production code reads a claim or a message's evidence: a second reader would read it unchecked.
hits="$(arch_scan '"claim"|path\("evidence"\)' "^\./${nats}/(SourcedClaims|ClaimsWiring)\.java:" drop '*.java' | grep '^\./agent-runtime/' || true)"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "reads a claim or evidence outside the one reading point: ${line}"
done <<<"${hits}"
# 5. The tests that prove the check and the off switch are kept (tests-no-silent-removal guards their removal).
for t in aClaimWhoseRefIsAKeyTheAgentProducedIsSupported anUnknownKeyIsUnsupportedAndStaysVisible anotherAgentsKeyDoesNotBackThisAgentsClaim \
  claimsAreNeverDroppedEvenPastTheCap withTheSwitchOffTheSynthesisReadsTheThreadExactlyAsBeforeClaimsExisted \
  claimsOff_aReviewReadsTheThreadExactlyAsBeforeClaimsExisted; do
  grep -rqE "void ${t}\(" agent-runtime/src/test --include='*.java' || arch_fail "the test ${t} is gone: nothing proves that a claim is checked and never dropped"
done
arch_done
