#!/usr/bin/env bash
# Rule: seam-table-has-rule
# ADL: NEVER [seam-table-has-rule] a row of the seam table in docs/concepts/the-table-and-the-harnesses.md has an empty Kept by cell, names a rule id that is not in architecture/adl, or says None without a reason in words after it: every seam either names a rule that exists or says why it has none
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: awk over the docs table and grep over the ADL ids.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init seam-table-has-rule "${1:-}"
bt=$'\x60'
doc=docs/concepts/the-table-and-the-harnesses.md
# Rule ids come from this repository's ADL (the rules are not part of a fixture's tree).
ids="$(grep -hoE '^(ASSERT|NEVER|WHEN) \[[a-z0-9-]+\]' "${ARCH_DIR}"/adl/*.adl | sed 's/.*\[\(.*\)\]/\1/')"
if [ ! -f "${doc}" ]; then
  arch_fail "${doc} is missing, so nothing can be checked"
  arch_done
fi
# The table starts at the header row that begins "| Layer |" and ends at the first line that is not a row. One line per row:
# the row's first cell, a tab, its last cell.
rows="$(awk -F'|' '/^\| Layer \|/{t=1; next} t && /^\|[-| ]+\|$/{next} t && /^\|/{
  last=$(NF-1); first=$2; gsub(/^ +| +$/, "", first); gsub(/^ +| +$/, "", last); print first "\t" last; next} t{exit}' "${doc}")"
if [ -z "${rows}" ]; then
  arch_fail "${doc} has no seam table (a table whose header starts with Layer), so nothing can be checked"
  arch_done
fi
if ! grep -qE '^\| Layer \|.*\| Kept by \|$' "${doc}"; then
  arch_fail "the seam table of ${doc} has no Kept by column"
fi
while IFS=$'\t' read -r layer kept; do
  if [ -z "${kept}" ]; then
    arch_fail "the ${layer} seam has an empty Kept by cell: name a rule, or say None and why"
  elif [[ "${kept,,}" == none* ]]; then
    reason="${kept:4}"; reason="${reason#[ :]}"
    [ "$(wc -w <<<"${reason}")" -ge 4 ] || arch_fail "the ${layer} seam says None without a reason: after None (in any case) write at least four words saying why the seam has no rule, or name a rule: ${kept}"
  else
    named="$(grep -oE "${bt}[a-z0-9-]+${bt}" <<<"${kept}" | tr -d "${bt}")"
    [ -n "${named}" ] || arch_fail "the ${layer} seam names no rule id in backticks: ${kept}"
    for id in ${named}; do
      grep -qx "${id}" <<<"${ids}" || arch_fail "the ${layer} seam names ${id}, which is not a rule in architecture/adl"
    done
  fi
done <<<"${rows}"
arch_done
