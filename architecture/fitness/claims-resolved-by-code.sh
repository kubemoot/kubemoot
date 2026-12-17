#!/usr/bin/env bash
# Rule: claims-resolved-by-code
# ADL: ASSERT [claims-resolved-by-code] when a crew turns claims on (spec.claims.sourced), every ref of every claim in a finding is resolved by code before the review and the synthesis read it: SourcedClaims.read, with no model, is the one reading point, called by the coordinator's and the agents' thread formatting through one shared ClaimsWiring, and it marks a claim with no ref, or with a ref that is not the key of a stored result the same agent produced in the same thread or the label of a document that agent was given, as unsupported; an unresolved claim is marked, never dropped and never repaired, no other production code reads a claim, and with the switch off nothing changes (the operator sets the variable only when the Crew asks, the sidecar publishes no claim or ref, and the readers return every text as sent)
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code (read once, filtered per file) judged by grep; the proving tests are found by grep -r over the test tree, which no reader covers.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init claims-resolved-by-code "${1:-}"
nats="agent-runtime/src/main/java/ai/kubemoot/agent/nats"
check="${nats}/SourcedClaims.java"
reading="${nats}/ClaimsReading.java"
wiring="${nats}/ClaimsWiring.java"
coordinator="${nats}/DiscussionOrchestrator.java"
agent="${nats}/DiscussionSubscriber.java"
env="operator/internal/controller/agent_controller.go"
sidecar="agent-sidecar/internal/bus/turnrun.go"
CODE="$(arch_read_production_code)" || CODE=""

# body <file>: the code lines of one file, without their path and line number.
body() {
  awk -v p="./$1:" 'index($0, p) == 1' <<<"${CODE}" | sed -E 's/^[^:]*:[0-9]+://'
}
# has <file> <regex>: a code line of the file matches.
has() {
  local text
  text="$(body "$1")"
  grep -qE -- "$2" <<<"${text}"
}
# require <case> <file> <regex> <what>: the file, when it exists, holds the line; a missing file is the case a-file-is-missing.
require() {
  [ -f "$2" ] || return 0
  has "$2" "$3" || arch_fail "$1" "$2 $4"
}
# forbid <case> <file> <regex> <what>: the file, when it exists, holds no such line.
forbid() {
  [ -f "$2" ] || return 0
  ! has "$2" "$3" || arch_fail "$1" "$2 $4"
}
# outside <regex> <skip-regex>: the agent runtime code lines that match and whose path does not match skip-regex.
outside() {
  grep -iE -- "$1" <<<"${CODE}" | grep '^\./agent-runtime/' | grep -vE -- "$2" || true
}

# a-file-is-missing
for f in "${check}" "${reading}" "${wiring}" "${coordinator}" "${agent}" "${env}" "${sidecar}"; do
  [ -f "${f}" ] || arch_fail a-file-is-missing "${f} is missing, so nothing can be checked"
done

# check-calls-a-model
forbid check-calls-a-model "${check}" 'ChatService|ChatModel|langchain4j|simpleLlmCall' "calls a model: a claim is checked by code alone"

# check-filters-its-claims
forbid check-filters-its-claims "${check}" '\.removeIf\(|\.filter\(|\.skip\(|\.limit\(' "filters its claims: an unresolved claim is marked, never dropped"

# check-no-longer-marks
require check-no-longer-marks "${check}" 'UNSUPPORTED' "no longer marks a claim as unsupported"

# check-ignores-the-agents-keys
require check-ignores-the-agents-keys "${check}" 'sources\.producedKey\(' "no longer asks whether the agent produced the key a ref names"

# check-ignores-document-labels
require check-ignores-document-labels "${check}" 'sources\.givenLabel\(' "no longer asks whether the agent was given the document label a ref names"

# synthesis-reads-unchecked
require synthesis-reads-unchecked "${coordinator}" 'claimsWiring\.reading\(\)\.of\(' "does not read a thread through the claims reading"
require synthesis-reads-unchecked "${coordinator}" 'claimsOfThread\.read\(msg\.agentName' "formats a message without the claims reading"

# review-reads-unchecked
require review-reads-unchecked "${agent}" 'claimsWiring\.reading\(\)\.of\(' "does not read a thread through the claims reading"
require review-reads-unchecked "${agent}" 'claimsOfThread\.read\(msg\.agentName' "formats a message without the claims reading"

# reading-skips-the-check
require reading-skips-the-check "${reading}" 'SourcedClaims\.read\(' "does not read through SourcedClaims.read"

# second-copy-of-the-wiring
require second-copy-of-the-wiring "${wiring}" 'ClaimsReading\.fromConfig\(' "does not build the reading from the operator's switch"
copies="$(outside 'ClaimsReading\.fromConfig\(' "^\./${nats}/(ClaimsWiring|ClaimsReading)\.java:")"
while IFS= read -r line; do
  [ -z "${line}" ] || arch_fail second-copy-of-the-wiring "builds a claims reading outside the shared ClaimsWiring: ${line}"
done <<<"${copies}"

# another-reader-of-claims
hits="$(outside '"claim"|path\("evidence"\)' "^\./${nats}/(SourcedClaims|ClaimsWiring)\.java:")"
while IFS= read -r line; do
  [ -z "${line}" ] || arch_fail another-reader-of-claims "reads a claim or evidence outside the one reading point: ${line}"
done <<<"${hits}"

# off-reading-is-not-the-identity
require off-reading-is-not-the-identity "${reading}" 'if \(!on\) \{' "no longer returns the identity reader when the switch is off"

# off-adds-prompt-text
require off-adds-prompt-text "${reading}" 'return on \? [A-Za-z]+\(\) : ""' "adds prompt text when the switch is off"

# operator-sets-the-variable-always
require operator-sets-the-variable-always "${env}" 'crew == nil \|\| crew\.Spec\.Claims == nil \|\| !crew\.Spec\.Claims\.Sourced' "sets the claims variable without the Crew asking"

# sidecar-publishes-claims-always
require sidecar-publishes-claims-always "${sidecar}" 'if !claimsSourced \{' "does not guard the claims with the Crew's switch"
require sidecar-publishes-claims-always "${sidecar}" 'WithoutClaims\(' "publishes a harness's claims and refs whatever the Crew asked"

# proving-tests-kept
for t in aClaimWhoseRefIsAKeyTheAgentProducedIsSupported anUnknownKeyIsUnsupportedAndStaysVisible anotherAgentsKeyDoesNotBackThisAgentsClaim \
  claimsAreNeverDroppedEvenPastTheCap withTheSwitchOffTheSynthesisReadsTheThreadExactlyAsBeforeClaimsExisted \
  claimsOff_aReviewReadsTheThreadExactlyAsBeforeClaimsExisted; do
  found="$(grep -rlE "void ${t}\(" agent-runtime/src/test --include='*.java' 2>/dev/null || true)"
  [ -n "${found}" ] || arch_fail proving-tests-kept "the test ${t} is gone: nothing proves that a claim is checked and never dropped"
done
arch_done
