#!/usr/bin/env bash
# Rule: independent-subcrew-shares-nothing
# ADL: NEVER [independent-subcrew-shares-nothing] an independent sub-crew is granted the parent's streams or buckets, or has its crew-scope memory seeded from the parent's, because its value is a view the table did not shape
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the Recruitment controller files, judged by grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init independent-subcrew-shares-nothing "${1:-}"

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# controller_lines: the production lines of the Recruitment controller files.
lines="$(grep -E '^\./operator/internal/controller/recruitment[a-z_]*\.go:' <<<"${code}" || true)"

# independent-subcrew-shares-nothing/nothing-read: with no recruit make file in the tree nothing was checked, and the other cases are not judged.
if [ -z "$(grep -E '^\./operator/internal/controller/recruitment_make\.go:' <<<"${lines}" || true)" ]; then
  arch_fail nothing-read "the tree holds no operator/internal/controller/recruitment_make.go, so nothing can be checked"
  arch_done
  exit $?
fi

# report_matches <case> <pattern> <what>: one failure per line of the controller files that matches the pattern.
report_matches() {
  local hit
  while IFS= read -r hit; do
    [ -n "${hit}" ] || continue
    arch_fail "$1" "${hit%%:*} line $(cut -d: -f2 <<<"${hit}") $3"
  done < <(grep -E "$2" <<<"${lines}" | sed -E 's/^(\.\/[^:]+:[0-9]+):.*/\1/' || true)
}

# independent-subcrew-shares-nothing/grants-the-parents-bus-assets: an identifier that joins the parent to a stream, bucket, subject or grant.
report_matches grants-the-parents-bus-assets '[Pp]arent[A-Za-z]*(Stream|Bucket|Subject|Grant)|(Stream|Bucket|Subject|Grant)[A-Za-z]*Parent' "joins the parent's bus assets to the sub-crew"

# independent-subcrew-shares-nothing/seeds-memory-from-the-parent: an identifier that seeds, copies or imports memory into the sub-crew.
report_matches seeds-memory-from-the-parent '[sS]eed[A-Za-z]*|[cC]opyFacts|[cC]opyMemory|[iI]mportFacts|[iI]mportMemory|FromParent' "seeds the sub-crew's memory from the parent's"
arch_done
