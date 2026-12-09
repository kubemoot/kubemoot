#!/usr/bin/env bash
# Rule: seam-table-has-rule
# ADL: NEVER [seam-table-has-rule] a row of the seam table names no rule that exists and gives no reason in words for having none
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: awk over the seam table of the docs (no library reader reads a document), and the rule ids of arch_statements.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init seam-table-has-rule "${1:-}"

page=docs/concepts/the-table-and-the-harnesses.md

# The rule ids that architecture/adl holds (headlines only, never a case).
rules="$(arch_statements | awk -F'\t' '$4 != "" && index($4, "/") == 0 { print $4 }' | sort -u | tr '\n' ' ')"

# The awk program reads the first table whose header starts with Layer and prints one "<case><TAB><message>" per finding.
# It prints nothing-read when the page holds no such table.
table_findings() {
  awk -v rules="${rules}" '
    function trim(s) { gsub(/^[[:space:]]+|[[:space:]]+$/, "", s); return s }
    function cells(line, arr,   s) { s = trim(line); sub(/^\|/, "", s); sub(/\|$/, "", s); return split(s, arr, "|") }
    function words(s,   n, i, k, w) { n = split(s, w, /[[:space:]]+/); k = 0; for (i = 1; i <= n; i++) if (w[i] ~ /[A-Za-z0-9]/) k++; return k }
    function check_ids(cell, row,   rest, id) {
      rest = cell
      if (rest !~ /`[^`]+`/) { print "no-rule-named\trow " row ": the Kept by cell names no rule id in backticks: " cell; return }
      while (match(rest, /`[^`]+`/)) {
        id = substr(rest, RSTART + 1, RLENGTH - 2)
        if (!(id in known)) print "unknown-rule\trow " row ": " id " is no rule of architecture/adl"
        rest = substr(rest, RSTART + RLENGTH)
      }
    }
    function check_row(line,   n, c, cell) {
      n = cells(line, c); cell = (idx <= n) ? trim(c[idx]) : ""
      if (cell == "") { print "empty-cell\trow " row ": the Kept by cell is empty: " trim(c[1]); return }
      if (tolower(cell) ~ /^none([^a-z0-9]|$)/) {
        if (words(substr(cell, 5)) < 4) print "none-without-reason\trow " row ": None gives fewer than four words of reason: " cell
        return
      }
      check_ids(cell, row)
    }
    BEGIN { n = split(rules, r, " "); for (i = 1; i <= n; i++) known[r[i]] = 1 }
    state == 0 && /^[[:space:]]*\|[[:space:]]*Layer/ {
      state = 1; n = cells($0, h); idx = 0
      for (i = 1; i <= n; i++) if (tolower(trim(h[i])) == "kept by") idx = i
      if (idx == 0) { print "no-kept-by-column\tthe seam table has no Kept by column"; state = 3 }
      next
    }
    state == 1 { state = 2; row = 0; if ($0 ~ /^[[:space:]]*\|[-: |]+$/) next }
    state == 2 && /^[[:space:]]*\|/ { row++; check_row($0); next }
    state == 2 { state = 3 }
    END { if (state == 0) print "nothing-read\tthe page holds no seam table (a table whose header starts with Layer)" }
  ' "${page}"
}

# seam-table-has-rule/nothing-read: a missing page, or a page with no seam table; no other case is judged then.
if [ ! -f "${page}" ]; then
  arch_fail nothing-read "${page} is missing, so nothing was checked"
else
  # Cases: empty-cell, unknown-rule, no-rule-named, none-without-reason, no-kept-by-column, and nothing-read for a page without a table.
  # A Kept by cell that says None with four words of reason, and one that names several rules, are allowed
  # (seam-table-has-rule/none-with-reason, seam-table-has-rule/several-rules).
  while IFS=$'\t' read -r case_id message; do
    [ -n "${case_id}" ] && arch_fail "${case_id}" "${page}: ${message}"
  done < <(table_findings)
fi
arch_done
