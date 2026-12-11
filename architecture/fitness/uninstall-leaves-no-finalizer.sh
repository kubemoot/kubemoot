#!/usr/bin/env bash
# Rule: uninstall-leaves-no-finalizer
# ADL: NEVER [uninstall-leaves-no-finalizer] a kubemoot.ai object finishes its deletion while a finalizer the operator owns still holds something it guards, so the operator can be removed before the cleanup is done
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Cases: ragsource-leaves-store embeddingmodel-leaves-store
# Engine: awk over the source files.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init uninstall-leaves-no-finalizer "${1:-}"

# check_deletion <case> <file> <receiver>: the body of <receiver>.handleDeletion reads the result of releaseVectorStore, and a
# Secret still there returns before the finalizer is removed.
check_deletion() {
  local case="$1" file="$2" receiver="$3" body release_line guard_line remove_line
  if [ ! -f "${file}" ]; then
    arch_fail "${case}" "${file} does not exist, so nothing can be checked"
    return
  fi
  body="$(awk -v head="func (r *${receiver}) handleDeletion(" 'index($0, head) == 1 { on = 1 } on { print } on && /^}/ { exit }' "${file}" | grep -vE '^[[:space:]]*//')"
  if [ -z "${body}" ]; then
    arch_fail "${case}" "${file} has no handleDeletion for ${receiver}, so its deletion cannot be read"
    return
  fi
  release_line="$(grep -nE '^[[:space:]]*released,[[:space:]]*[a-z]+[[:space:]]*:?=[[:space:]]*releaseVectorStore\(' <<<"${body}" | head -n 1 | cut -d: -f1)"
  guard_line="$(grep -nE 'if[[:space:]]+!released' <<<"${body}" | head -n 1 | cut -d: -f1)"
  remove_line="$(grep -n 'removeFinalizer(' <<<"${body}" | head -n 1 | cut -d: -f1)"
  if [ -z "${release_line}" ] || [ -z "${guard_line}" ] || [ -z "${remove_line}" ] || [ "${guard_line}" -gt "${remove_line}" ]; then
    arch_fail "${case}" "${receiver} handleDeletion does not hold the finalizer while releaseVectorStore reports the vector store Secret still there"
  fi
}

check_deletion ragsource-leaves-store operator/internal/controller/ragsource_controller.go RAGSourceReconciler
check_deletion embeddingmodel-leaves-store operator/internal/controller/embeddingmodel_controller.go EmbeddingModelReconciler
arch_done
