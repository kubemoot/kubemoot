#!/usr/bin/env bash
# Rule: generated-ragsource-reconciled
# ADL: NEVER [generated-ragsource-reconciled] production code creates a RAGSource in a file that does not also keep an existing one in step with the desired spec through patchGeneratedRAGSource, or lets that function write a RAGSource the operator did not generate: it patches only an object controlled by the owner or carrying the operator's managed-by label and a generated component, and leaves a same-named RAGSource a person made as it is, reported on the owner; it deletes one (deleteGeneratedRAGSource) only when the owner controls it by owner reference, never on the labels alone. A generator that only creates leaves the object with the installation's earlier answers, for example an embedding model that has since changed
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep over the operator's controllers.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init generated-ragsource-reconciled "${1:-}"
# Engine: grep. A production file of the controllers that creates a RAGSource (a Create of a variable named for one) must
# also call patchGeneratedRAGSource, the one way an existing generated RAGSource is brought to the desired spec. A tree
# without the controllers has nothing to check, which is a failure.
dir=operator/internal/controller
files="$(find "${dir}" -maxdepth 1 -name '*.go' ! -name '*_test.go' 2>/dev/null | sort)"
if [ -z "${files}" ]; then
  arch_fail "${dir} holds no controllers, so nothing can be checked"
else
  while IFS= read -r f; do
    [ -n "${f}" ] || continue
    if grep -qE '\.Create\(ctx, *[A-Za-z]*([Rr][Aa][Gg][Ss]ource)\b' "${f}" && ! grep -q 'patchGeneratedRAGSource' "${f}"; then
      arch_fail "${f} creates a RAGSource but never keeps an existing one in step with the desired spec"
    fi
  done <<<"${files}"
fi
# The one function that writes an existing generated RAGSource checks ownership before it patches: its body asks
# isGeneratedRAGSource first, and that function reads the controller reference (IsControlledBy). Without the helper
# file, or without either check, an object a person made under the generated name would be rewritten.
helper="${dir}/generated_ragsource.go"
if [ -f "${helper}" ]; then
  body="$(awk '/^func patchGeneratedRAGSource\(/{f=1} f{print} f&&/^}/{exit}' "${helper}")"
  if [ -z "${body}" ]; then
    arch_fail "${helper} does not define patchGeneratedRAGSource"
  else
    check_line="$(grep -n 'isGeneratedRAGSource(' <<<"${body}" | head -n 1 | cut -d: -f1)"
    patch_line="$(grep -n '\.Patch(' <<<"${body}" | head -n 1 | cut -d: -f1)"
    if [ -z "${check_line}" ] || [ -z "${patch_line}" ] || [ "${check_line}" -gt "${patch_line}" ]; then
      arch_fail "patchGeneratedRAGSource patches without first checking that the RAGSource is the operator's own (isGeneratedRAGSource)"
    fi
  fi
  awk '/^func isGeneratedRAGSource\(/{f=1} f{print} f&&/^}/{exit}' "${helper}" | grep -q 'IsControlledBy' ||
    arch_fail "isGeneratedRAGSource does not check the controller reference (IsControlledBy)"
elif [ -n "${files}" ]; then
  arch_fail "${helper} is missing, so nothing checks that a generated RAGSource is the operator's own"
fi
# Deleting is stricter than patching: the owner must control the object, and the controllers delete through the one helper.
if [ -f "${helper}" ]; then
  awk '/^func deleteGeneratedRAGSource\(/{f=1} f{print} f&&/^}/{exit}' "${helper}" | grep -q 'IsControlledBy' ||
    arch_fail "deleteGeneratedRAGSource does not require the owner to control the RAGSource (IsControlledBy)"
  direct="$(grep -rnE '\.Delete\(ctx, *(rs|ragSource)\b' "${dir}" --include='*.go' 2>/dev/null | grep -v '_test.go' | grep -v "${helper}" | grep -v 'ragsource_controller.go' || true)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "deletes a RAGSource without deleteGeneratedRAGSource: ${line}"
  done <<<"${direct}"
fi
arch_done
