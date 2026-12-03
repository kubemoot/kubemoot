#!/usr/bin/env bash
# Rule: memory-erasure-survives-import
# ADL: ASSERT [memory-erasure-survives-import] every erasure path of the Moot store (by conversation, by person, by scope, by id) writes a forgotten record holding only a keyed hash of the fact's scope and identifier and the time, on both backends; a write or an import of a fact with such a record is refused with the reason forgotten, and the operator's import asks the store before it writes
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init memory-erasure-survives-import "${1:-}"

store=moot-store/internal/store/forgotten.go
nats=moot-store/internal/natsstore
pg=moot-store/internal/pgstore
imp=operator/internal/controller/memory_import.go

# need <file> <regex> <least> <what>: the file holds the regex on at least <least> non-comment lines.
need() {
  local n
  n="$(grep -v '^[[:space:]]*//' "$1" 2>/dev/null | grep -cE "$2")"
  [ "${n:-0}" -ge "$3" ] || arch_fail "$1 must hold $4 (found ${n:-0}, need $3)"
}

need "${store}" 'const ReasonForgotten = "forgotten"' 1 'the reason a forgotten fact is refused with'
need "${store}" 'func ForgottenKey\(' 1 'the keyed hash of a fact'"'"'s scope and identifier'
# Every erasure path leaves a record: facts erased by scope or person, by a conversation or person that was
# their last source, and by id.
need "${nats}/erase.go" 'recordForgotten\(' 2 'a forgotten record where a scope is erased and where the last source of a fact is erased'
need "${nats}/memory.go" 'recordForgotten\(' 1 'a forgotten record where one fact is deleted by id'
need "${nats}/memory.go" 'isForgotten\(' 1 'the forgotten check of a write'
need "${pg}/erase.go" 'recordForgotten\(' 1 'a forgotten record where the last source of a fact is erased'
need "${pg}/erase.go" 'forgetAll\(' 2 'a forgotten record for every fact erased by person or by scope'
need "${pg}/memory.go" 'recordForgotten\(' 1 'a forgotten record where one fact is deleted by id'
need "${pg}/memory.go" 'isForgotten\(' 1 'the forgotten check of a write'
# The record holds the time and nothing of the fact.
rec="$(awk '/^type forgottenRec struct/ {on=1; next} on && /^}/ {exit} on {print}' "${nats}/forgotten.go" 2>/dev/null)"
extra="$(grep -vE '^[[:space:]]*(//.*)?$|^[[:space:]]*At[[:space:]]+time\.Time' <<<"${rec}")"
{ [ -n "${rec}" ] && [ -z "${extra}" ]; } || arch_fail "${nats}/forgotten.go: forgottenRec must hold the time and nothing else, found: ${extra:-no record type}"
cols="$(awk '/CREATE TABLE forgotten/ {on=1; next} on && /^\)/ {exit} on {print $1}' "${pg}"/migrations/*forgotten*.sql 2>/dev/null | tr '\n' ' ')"
[ "${cols}" = "key at " ] || arch_fail "the PostgreSQL forgotten table must have the columns key and at and nothing else, found: ${cols:-no table}"
# The operator's import asks the store which ids it forgot, and refuses them before it writes.
need "${imp}" 'editor\.Forgotten\(' 1 'the question to the store before the import writes'
need "${imp}" 'forgotten\[p\.Fact\.ID\]' 1 'the refusal of a fact the store forgot'
need "${imp}" 'storeReasonForgotten' 1 'the mapping of the store'"'"'s forgotten rejection'

if [ "${FAILURES}" -eq 0 ]; then
  (cd moot-store && go test -short -count=1 -run 'TestContract/(Forget|ForgottenIs|HousekeepingForgets|ForgottenRefuses|EraseScopeMoot)|TestForgottenRecordsAreContentFree|TestARotatedHashKey' ./internal/natsstore/ >&2) ||
    arch_fail "the Moot store's forgotten-record tests do not pass on the NATS backend"
  (cd operator && go test -short -count=1 -run 'TestAnExportTakenBeforeAnErasure|TestAnImportRefusesOnlyTheFactsTheScopeForgot|TestAStoreRejectionAsForgotten|TestAnImportThatCannotAsk' ./internal/controller/ >&2) ||
    arch_fail "the operator's import tests of erased facts do not pass"
fi
arch_done
