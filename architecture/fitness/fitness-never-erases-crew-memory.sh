#!/usr/bin/env bash
# Rule: fitness-never-erases-crew-memory
# ADL: NEVER [fitness-never-erases-crew-memory] fitness code erases a crew's or the Moot's scope: the operator's fitness controllers and the fitness runner name no crew, Moot or person scope, call no erasure, promotion or fact deletion of the Moot store other than a trial's, and reach the store's erasure only through MemoryPurger, whose one erasing method is EraseTrial
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep over the production Go sources of the fitness controllers and the fitness runner, and an awk read of the MemoryPurger interface (no depguard: the names are in strings as well as in imports).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init fitness-never-erases-crew-memory "${1:-}"
# The fitness controllers (fitness_*.go, crewfitness*.go) and the runner. Tests and comments never count.
fitness='^\./(operator/internal/controller/(fitness_|crewfitness)[^/]*|fitness-runner/[^/]*)\.go:'
names='EraseCrew|EraseScope|EraseConversation|ErasePrincipal|PromoteCrew|DeleteFact|ScopeCrew|ScopeMoot|ScopePerson|/v1/erase/|/v1/memory/(delete|promote)'
hits="$(arch_scan "${names}" '' drop '*.go' | grep -E "${fitness}" || true)"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "fitness code reaches memory a trial does not own: ${line}"
done <<<"${hits}"
# The anchor, checked in the main shell: the one door fitness code erases through, and what it can erase.
purger=operator/internal/controller/fitness_trials.go
if [ ! -f "${purger}" ]; then
  arch_fail "${purger} not found, so the MemoryPurger interface cannot be checked"
else
  methods="$(awk '/^type MemoryPurger interface/ {in_i=1; next} in_i && /^}/ {exit} in_i && /^[[:space:]]+[A-Z][A-Za-z]*\(/ {sub(/\(.*/, ""); gsub(/[[:space:]]/, ""); print}' "${purger}")"
  if ! grep -qx 'EraseTrial' <<<"${methods}"; then
    arch_fail "${purger}: MemoryPurger has no EraseTrial method"
  fi
  while IFS= read -r method; do
    case "${method}" in
      ''|Namespace|EraseTrial) ;;
      *) arch_fail "${purger}: MemoryPurger offers ${method}, and the only thing it may erase is a trial" ;;
    esac
  done <<<"${methods}"
fi
arch_done
