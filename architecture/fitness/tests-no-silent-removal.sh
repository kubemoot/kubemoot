#!/usr/bin/env bash
# Rule: tests-no-silent-removal
# ADL: NEVER [tests-no-silent-removal] a pull request deletes a test, or removes test cases from a file that stays, unless a commit says feat!, BREAKING CHANGE or Removes, or names the removed test
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init tests-no-silent-removal "${1:-}"
# Applies to a pull request: ARCH_BASE names the base. A test name that the diff removes and does not
# add back anywhere (a move or a rename keeps the name) needs a recorded decision.
base="${ARCH_BASE:-}"
if [ -z "${base}" ]; then
  echo "note [${RULE}]: no ARCH_BASE, so there is no pull request diff to read; the gate runs on pull requests" >&2
else
  files='([_]test[.]go|[.]test[.]ts|[.]spec[.]ts|Test[.]java|IT[.]java|(^|/)test_[^/]*[.]py)$'
  names="$(git diff -M -U0 --no-color "${base}...HEAD" 2>/dev/null | awk -v q="'" -v files="${files}" '
    /^diff --git / { f = $4; sub(/^b\//, "", f); intest = (f ~ files); next }
    /^(--- (a\/|\/dev\/null)|\+\+\+ (b\/|\/dev\/null))/ { annot = 0; if ($1 == "---" && $2 != "/dev/null") { g = $2; sub(/^a\//, "", g); intest = (g ~ files) } ; next }
    /^@@/ { annot = 0; next }
    !intest { next }
    /^[-+]/ {
      sign = substr($0, 1, 1); line = substr($0, 2); name = ""
      if (match(line, /func (Test|Fuzz)[A-Za-z0-9_]*/)) name = substr(line, RSTART + 5, RLENGTH - 5)
      else if (match(line, /t\.Run\("[^"]+"/)) name = substr(line, RSTART + 7, RLENGTH - 8)
      else if (match(line, "(^|[^A-Za-z0-9_.])(it|test|describe)([.][a-z]+)*[(][" q "\"`][^" q "\"`]+[" q "\"`]")) {
        s = substr(line, RSTART, RLENGTH); sub("^[^" q "\"`]*[" q "\"`]", "", s); sub("[" q "\"`]$", "", s); name = s
      }
      else if (line ~ /@(Test|ParameterizedTest|RepeatedTest)([^A-Za-z]|$)/ && line !~ /void /) annot = 1
      else if (match(line, /void [A-Za-z0-9_]+\(/) && f ~ /(Test|IT)\.java$/) {
        if (annot || line ~ /@(Test|ParameterizedTest|RepeatedTest)/) name = substr(line, RSTART + 5, RLENGTH - 6)
        annot = 0
      }
      else if (f ~ /_test\.go$/ && match(line, /(name|desc|description|title):[[:space:]]*"[^"]+"/)) {
        name = substr(line, RSTART, RLENGTH); sub(/^[a-z]+:[[:space:]]*"/, "", name); sub(/"$/, "", name)
      }
      else if (match(line, /def test_[A-Za-z0-9_]+/)) name = substr(line, RSTART + 4, RLENGTH - 4)
      if (name != "") print sign "\t" name
    }')"
  removed="$(comm -23 <(awk -F'\t' '$1=="-"{print $2}' <<<"${names}" | LC_ALL=C sort -u) <(awk -F'\t' '$1=="+"{print $2}' <<<"${names}" | LC_ALL=C sort -u))"
  if [ -n "${removed}" ] && ! arch_has_marker "${base}"; then
    msgs="$(arch_commit_messages "${base}")"
    while IFS= read -r name; do
      [ -n "${name}" ] || continue
      grep -qwF -- "${name}" <<<"${msgs}" ||
        arch_fail "removes the test '${name}' and no commit says feat!, BREAKING CHANGE, a 'Removes:' line, or names it"
    done <<<"${removed}"
  fi
fi
arch_done
