#!/usr/bin/env bash
# Rule: dashboard-behaviors-tested
# ADL: NEVER [dashboard-behaviors-tested] a dashboard behavior defined in this component has no Playwright test in the end-to-end tests that carries its id as a tag
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_statements for the DEFINE BEHAVIOR ids, and awk over each end-to-end spec file of dashboard/e2e (comment lines dropped, lines joined) for the tag of each test and whether the test is declared skipped.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init dashboard-behaviors-tested "${1:-}"
e2e=dashboard/e2e

# The behaviors this rule keeps: the name of every DEFINE BEHAVIOR statement of the ADL, one per line.
behaviors() {
  arch_statements | awk -F'\t' '$3 == "DEFINE" && $5 ~ /^DEFINE BEHAVIOR / { split($5, words, " "); print words[3] }'
}

# The awk program that reads one spec file as a single line and prints "<id> <run|skipped>" for every behavior tag.
# The status is skipped when the test the tag belongs to (the last test call before it) is test.skip or test.fixme.
tags_program() {
  cat <<'AWK'
function is_skipped(before,    last, rest) {
  last = ""; rest = before
  while (match(rest, /(^|[^A-Za-z0-9_.])(test|it)(\.[a-z]+)*\(/)) { last = substr(rest, RSTART, RLENGTH); rest = substr(rest, RSTART + RLENGTH) }
  return (last ~ /\.(skip|fixme)\(/)
}
function emit_ids(tagtext, status,    rest) {
  rest = tagtext
  while (match(rest, /@[a-z0-9]+(-[a-z0-9]+)*/)) { print substr(rest, RSTART + 1, RLENGTH - 1), status; rest = substr(rest, RSTART + RLENGTH) }
}
{
  seen = ""; rest = $0
  while (match(rest, /tag:[[:space:]]*(\[[^]]*\]|'[^']*'|"[^"]*")/)) {
    start = RSTART; len = RLENGTH
    seen = seen substr(rest, 1, start - 1)
    emit_ids(substr(rest, start, len), is_skipped(seen) ? "skipped" : "run")
    seen = seen substr(rest, start, len); rest = substr(rest, start + len)
  }
}
AWK
}

# spec_files: every Playwright spec file of the end-to-end tests, sorted.
spec_files() { find "${e2e}" -type f -name '*.spec.ts' -not -path '*/node_modules/*' 2>/dev/null | LC_ALL=C sort; }

# read_tags: "<id> <run|skipped>" for every tag of every spec file.
read_tags() {
  local f
  while IFS= read -r f; do
    grep -vE '^[[:space:]]*(//|/\*|\*)' "${f}" | tr '\n' ' ' | awk -f <(tags_program)
  done < <(spec_files)
}

# judge <id> <tags>: the case a behavior breaks, if any.
judge() {
  local id="$1" tags="$2" run skipped
  run="$(grep -cxF "${id} run" <<<"${tags}")"
  skipped="$(grep -cxF "${id} skipped" <<<"${tags}")"
  # dashboard-behaviors-tested/tag-in-a-list: a tag listed with others counts, because read_tags reads every id of a list.
  # dashboard-behaviors-tested/tagged-loop: one declaration inside a loop is one tagged test, whatever its runs.
  # dashboard-behaviors-tested/unknown-tag: a tag that is no defined behavior is never judged, because only defined ids are looked up.
  if [ "${run}" -gt 0 ]; then return 0; fi
  if [ "${skipped}" -gt 0 ]; then
    arch_fail tagged-test-skipped "the behavior ${id} is tagged only on tests declared skipped or fixme under ${e2e}"
  else
    arch_fail no-tagged-test "the behavior ${id} has no test under ${e2e} tagged @${id}"
  fi
}

# dashboard-behaviors-tested/nothing-read: a tree with no spec file fails with this case alone, and no behavior is judged.
if [ -z "$(spec_files)" ]; then
  arch_fail nothing-read "no spec file under ${e2e}, so nothing was checked"
else
  tags="$(read_tags)"
  while IFS= read -r id; do
    [ -n "${id}" ] && judge "${id}" "${tags}"
  done < <(behaviors)
fi
arch_done
