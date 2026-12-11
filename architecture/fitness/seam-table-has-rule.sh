#!/usr/bin/env bash
# Rule: seam-table-has-rule
# ADL: NEVER [seam-table-has-rule] a row of the seam table names no rule that exists and gives no reason in words for having none
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: awk reads the seam table of the page named in the rule, the ADL reader of the library (arch_statements) lists the rule ids of architecture/adl, and bash judges each Kept by cell.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init seam-table-has-rule "${1:-}"

page=docs/concepts/the-table-and-the-harnesses.md
bt=$'\x60'

# table_rows: the first table whose header starts with Layer, one line per fact, tab separated: HEADER, NOKEPT (the header has no Kept by
# column) or ROW, the line number and the Kept by cell.
table_rows() {
  awk -F'|' '
    function trim(s) { gsub(/^[[:space:]]+|[[:space:]]+$/, "", s); return s }
    done_table { next }
    !in_table && /^[[:space:]]*\|/ && tolower(trim($2)) == "layer" {
      in_table = 1
      print "HEADER"
      for (i = 2; i < NF; i++) if (tolower(trim($i)) == "kept by") kept = i
      if (!kept) print "NOKEPT"
      next
    }
    in_table && !/^[[:space:]]*\|/ { done_table = 1; next }
    in_table && /^[[:space:]]*\|[[:space:]:-]*(\|[[:space:]:-]*)+$/ { next }
    in_table { printf "ROW\t%d\t%s\n", NR, kept ? trim($kept) : "" }
  ' "$1"
}

# rule_ids: the rule ids that architecture/adl of the repository holds (the library reads them), one per line.
rule_ids() {
  arch_statements | awk -F'\t' '$4 != "" { split($4, a, "/"); print a[1] }' | LC_ALL=C sort -u
}

# check_none <where> <cell>: a Kept by cell that says None gives at least four words of reason after it.
check_none() {
  local where="$1" reason words
  reason="$(sed -E 's/^[Nn][Oo][Nn][Ee]//' <<<"$2")"
  words="$(grep -oE '[[:alnum:]]+' <<<"${reason}" | wc -l)"
  [ "${words}" -ge 4 ] || arch_fail none-without-reason "${where}: Kept by says None with ${words} word(s) of reason: ${2}"
}

# check_rules <where> <cell> <ids>: a Kept by cell that does not say None names a rule id in backticks, and each must exist.
check_rules() {
  local where="$1" cell="$2" ids="$3" named id
  named="$(grep -oE "${bt}[^${bt}]+${bt}" <<<"${cell}" | tr -d "${bt}" || true)"
  if [ -z "${named}" ]; then
    arch_fail no-rule-named "${where}: Kept by names no rule id in backticks and does not say None: ${cell}"
    return 0
  fi
  while IFS= read -r id; do
    grep -qxF -- "${id}" <<<"${ids}" || arch_fail unknown-rule "${where}: Kept by names ${id}, which architecture/adl does not hold"
  done <<<"${named}"
}

# check_cell <where> <cell> <ids>: one row's Kept by cell.
check_cell() {
  local where="$1" cell="$2"
  if [ -z "${cell}" ]; then
    arch_fail empty-cell "${where}: Kept by is empty"
  elif [[ "${cell}" =~ ^[Nn][Oo][Nn][Ee]([^[:alnum:]]|$) ]]; then
    check_none "${where}" "${cell}"
  else
    check_rules "${where}" "${cell}" "$3"
  fi
}

# seam-table-has-rule/nothing-read: no page, no seam table, or a header with no row fails with this case, and no other case is judged.
if [ ! -f "${page}" ]; then
  arch_fail nothing-read "${page} is missing, so nothing was checked"
  arch_done
fi
facts="$(table_rows "${page}")"
rows="$(grep -c '^ROW' <<<"${facts}" || true)"
if ! grep -qx 'HEADER' <<<"${facts}"; then
  arch_fail nothing-read "${page} holds no seam table (a table whose header starts with Layer), so nothing was checked"
elif [ "${rows:-0}" -eq 0 ]; then
  arch_fail nothing-read "the seam table of ${page} holds a header and no row, so nothing was checked"
elif grep -qx 'NOKEPT' <<<"${facts}"; then
  # seam-table-has-rule/no-kept-by-column: the seam table has no Kept by column.
  arch_fail no-kept-by-column "the seam table of ${page} has no Kept by column"
else
  ids="$(rule_ids)"
  # seam-table-has-rule/empty-cell, unknown-rule, no-rule-named, none-without-reason: each row's Kept by cell, judged in check_cell.
  # seam-table-has-rule/none-with-reason and several-rules: allowed, never failed; honored in check_cell (a reasoned None is a seam; every rule named must exist).
  while IFS=$'\t' read -r kind line cell; do
    [ "${kind}" = ROW ] && check_cell "${page}:${line}" "${cell}" "${ids}"
  done <<<"${facts}"
fi
arch_done
