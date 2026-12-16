#!/usr/bin/env bash
# Rule: recruitment-never-twice
# ADL: ASSERT [recruitment-never-twice] the name of a seat, a sub-crew and a Recruitment is a function of the template or definition and the request id, so a request replayed or a reconcile repeated finds what it made and makes nothing more
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the recruit make file and the recruit intake, judged by grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init recruitment-never-twice "${1:-}"

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# name_lines: the production lines of the recruit make file and of the recruit intake package.
lines="$(grep -E '^\./operator/internal/(controller/recruitment_make\.go|recruitintake/[a-z_]*\.go):' <<<"${code}" || true)"

# recruitment-never-twice/nothing-read: with no recruit make file in the tree nothing was checked, and the other cases are not judged.
if [ -z "$(grep -E '^\./operator/internal/controller/recruitment_make\.go:' <<<"${lines}" || true)" ]; then
  arch_fail nothing-read "the tree holds no operator/internal/controller/recruitment_make.go, so nothing can be checked"
  arch_done
  exit $?
fi

# report_matches <case> <pattern> <what>: one failure per line of those files that matches the pattern.
report_matches() {
  local hit
  while IFS= read -r hit; do
    [ -n "${hit}" ] || continue
    arch_fail "$1" "${hit%%:*} line $(cut -d: -f2 <<<"${hit}") $3"
  done < <(grep -E "$2" <<<"${lines}" | sed -E 's/^(\.\/[^:]+:[0-9]+):.*/\1/' || true)
}

# recruitment-never-twice/names-from-time-or-chance: the clock, a random number or a generated id.
report_matches names-from-time-or-chance 'time\.|rand\.|uuid\.|UnixNano' "derives a name from the clock, a random number or a generated id"

# recruitment-never-twice/lets-the-server-name-it: generateName.
report_matches lets-the-server-name-it '[gG]enerateName' "lets the server name the object"
arch_done
