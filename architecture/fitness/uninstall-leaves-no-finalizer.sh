#!/usr/bin/env bash
# Rule: uninstall-leaves-no-finalizer
# ADL: NEVER [uninstall-leaves-no-finalizer] a kubemoot.ai object finishes its deletion while a finalizer the operator owns still holds something it guards, so the operator can be removed before the cleanup is done
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Cases: ragsource-leaves-store
# Engine: awk over the source file.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init uninstall-leaves-no-finalizer "${1:-}"
file=operator/internal/controller/ragsource_controller.go
if [ ! -f "${file}" ]; then
  arch_fail "${file} does not exist, so nothing can be checked"
  arch_done
fi

# The body of handleDeletion, without comment lines.
body="$(awk '/^func \(r \*RAGSourceReconciler\) handleDeletion\(/ { on = 1 } on { print } on && /^}/ { exit }' "${file}" | grep -vE '^[[:space:]]*//')"
if [ -z "${body}" ]; then
  arch_fail ragsource-leaves-store "${file} has no handleDeletion, so the RAGSource deletion cannot be read"
  arch_done
fi

# ragsource-leaves-store: the result of releaseVectorStore is read, and a Secret still there returns before the finalizer is removed.
release_line="$(grep -n 'releaseVectorStore(' <<<"${body}" | head -n 1 | cut -d: -f1)"
guard_line="$(grep -nE 'if[[:space:]]+!released' <<<"${body}" | head -n 1 | cut -d: -f1)"
remove_line="$(grep -n 'removeFinalizer(' <<<"${body}" | head -n 1 | cut -d: -f1)"
if [ -z "${release_line}" ] || ! grep -qE '^[[:space:]]*released,[[:space:]]*[a-z]+[[:space:]]*:?=[[:space:]]*releaseVectorStore\(' <<<"${body}" ||
  [ -z "${guard_line}" ] || [ -z "${remove_line}" ] || [ "${guard_line}" -gt "${remove_line}" ]; then
  arch_fail ragsource-leaves-store "handleDeletion does not hold the RAGSource's finalizer while releaseVectorStore reports the vector store Secret still there"
fi
arch_done
