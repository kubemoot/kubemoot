#!/usr/bin/env bash
# Rule: generated-ragsource-reconciled
# ADL: NEVER [generated-ragsource-reconciled] production code creates a RAGSource in a file that does not also keep an existing one in step with the desired spec (patchGeneratedRAGSource): a generator that only creates leaves the object with the installation's earlier answers, for example an embedding model that has since changed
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
arch_done
