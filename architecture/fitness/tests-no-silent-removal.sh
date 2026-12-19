#!/usr/bin/env bash
# Rule: tests-no-silent-removal
# ADL: NEVER [tests-no-silent-removal] a pull request deletes a test, or removes test cases from a file that stays, unless a commit says feat!, BREAKING CHANGE or Removes, or names the removed test
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: git diff of the pull request (ARCH_BASE...HEAD) read by awk for the names of tests and shell cases that each side holds, and the commit messages read through arch_has_marker and arch_commit_messages.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init tests-no-silent-removal "${1:-}"

# The test files of the four languages, and the shell test files (a .test.sh ending, or test- at the start and .sh at the end).
code_files='([_]test[.]go|[.]test[.]ts|[.]spec[.]ts|Test[.]java|IT[.]java|(^|/)test_[^/]*[.]py)$'
shell_files='([.]test[.]sh|(^|/)test-[^/]*[.]sh)$'

# The awk program that reads a diff and prints one line per test name on a changed line: sign, name, case id, file name.
# The case id says which way the name would be removed: the whole file deleted, a table row, a case of a file that stays.
names_program() {
  cat <<'AWK'
function basename(path,    parts, n) { n = split(path, parts, "/"); return parts[n] }
function put(sign, name, kind) { print sign "\t" name "\t" kind "\t" basename(file) }
function emit(sign, name, kind) {
  if (name == "") return
  if (sign == "-" && deleted) named++
  if (isdecl && sign == "+") hadd[name] = 1
  if (isdecl && sign == "-") hdel[name] = 1
  put(sign, name, kind)
}
# tests-no-silent-removal/skip-in-new-test: the skips of one hunk are decided at its end. A skip in a file the pull request adds, or in a test function it adds, is
# no removal (the test never ran); a skip on a named test is new unless the hunk also removes that name. A new subtest
# inside an existing test function is not a new test, so a skip in it is a disabled test.
function hunk_has_new_test(   n) { for (n in hadd) if (!(n in hdel)) return 1; return 0 }
function flush_hunk(   i, fresh) {
  for (i = 1; i <= nsk; i++) {
    if (sk_sign[i] == "S") { put("S", sk_name[i], "skipped-test"); continue }
    fresh = newfile || (sk_named[i] ? !(sk_name[i] in hdel) : hunk_has_new_test())
    if (!fresh) put("s", sk_name[i], "skipped-test")
  }
  nsk = 0; delete hadd; delete hdel
}
function add_skip(sign, line,    nm) {
  nm = skipname(line); nsk++; sk_sign[nsk] = (sign == "+") ? "s" : "S"; sk_name[nsk] = nm; sk_named[nsk] = (nm != basename(file))
}
function flush() { flush_hunk(); if (file != "" && deleted && code && named == 0) emit("-", basename(file), "deleted-test-file") }
function skipped(line) {
  if (line ~ /(^|[^A-Za-z0-9_])(it|test|describe)\.(skip|fixme)\(/ || line ~ /(^|[^A-Za-z0-9_.])x(it|describe|test)\(/) return 1
  if (file ~ /_test\.go$/ && line ~ /\.Skip(f|Now)?\(/) return 1
  return (line ~ /@Disabled/ || line ~ /@pytest\.mark\.skip([^A-Za-z]|$)/ || line ~ /@unittest\.skip([^A-Za-z]|$)/)
}
function skipname(line) {
  if (file ~ /[.](ts|js)$/ && match(line, "[(][\"" q "`][^\"" q "`]+[\"" q "`]")) return substr(line, RSTART + 2, RLENGTH - 3)
  return basename(file)
}
function quoted(s,    rest) { rest = substr(s, index(s, "\"") + 1); return substr(rest, 1, index(rest, "\"") - 1) }
function remember(path) { file = path; code = (path ~ codeRe); shell = (path ~ shellRe); intest = code || shell; deleted = 0; annot = 0; named = 0; newfile = 0 }
/^diff --git / { flush(); f = $4; sub(/^b\//, "", f); remember(f); next }
/^deleted file mode/ { deleted = 1; if (shell) emit("-", basename(file), "deleted-shell-test-file"); next }
/^new file mode/ { newfile = 1; if (shell) emit("+", basename(file), "moved-shell-case"); next }
/^(---|\+\+\+) / { annot = 0; next }
/^@@/ { flush_hunk(); annot = 0; next }
!intest { next }
!/^[-+]/ { next }
{
  sign = substr($0, 1, 1); line = substr($0, 2); isdecl = 0
  # A commented line is no test: a removed one was none, and an added one is the test parked, never added back (sign ~).
  if (line ~ /^[[:space:]]*(\/\/|#|\/\*|\*)/) { if (sign == "-") next; sign = "~" }
  if (shell) { if (!deleted && match(line, /^[[:space:]]*(#[[:space:]]*)?(check|expect)[[:space:]]+"[^"]+"/)) emit(sign, quoted(substr(line, RSTART, RLENGTH)), "removed-shell-case"); next }
  if (sign != "~" && skipped(line)) { add_skip(sign, line); next }
  kind = deleted ? "deleted-test-file" : "removed-cases-from-a-file"
  eachkind = deleted ? "deleted-test-file" : "removed-each-table-case"
  if (match(line, /func (\([^)]*\) )?(Test|Fuzz)[A-Za-z0-9_]*/)) {
    name = substr(line, RSTART, RLENGTH); sub(/^func (\([^)]*\) )?/, "", name); isdecl = 1
    emit(sign, name, (line ~ /func \(/ && !deleted) ? "removed-suite-method" : kind)
  }
  else if (line ~ /(it|test|describe)\.each/ && match(line, "[)][(][\"" q "`][^\"" q "`]+[\"" q "`]")) emit(sign, substr(line, RSTART + 3, RLENGTH - 4), eachkind)
  else if (match(line, "^[[:space:]]*(\\]\\)|`)[(][\"" q "`][^\"" q "`]+[\"" q "`]")) { name = substr(line, RSTART, RLENGTH); sub(/^[^(]*\(./, "", name); emit(sign, substr(name, 1, length(name) - 1), eachkind) }
  else if (match(line, /t\.Run\("[^"]+"/)) emit(sign, substr(line, RSTART + 7, RLENGTH - 8), kind)
  else if (match(line, "(^|[^A-Za-z0-9_.])(it|test|describe)([.][a-z]+)*[(][" q "\"`][^" q "\"`]+[" q "\"`]")) {
    s = substr(line, RSTART, RLENGTH); sub("^[^" q "\"`]*[" q "\"`]", "", s); sub("[" q "\"`]$", "", s); isdecl = 1; emit(sign, s, kind)
  }
  else if (line ~ /@(Test|ParameterizedTest|RepeatedTest)([^A-Za-z]|$)/ && line !~ /void /) annot = 1
  else if (match(line, /void [A-Za-z0-9_]+\(/) && file ~ /(Test|IT)\.java$/) {
    if (annot || line ~ /@(Test|ParameterizedTest|RepeatedTest)/) { isdecl = 1; emit(sign, substr(line, RSTART + 5, RLENGTH - 6), kind) }
    annot = 0
  }
  else if (file ~ /_test\.go$/ && match(line, /(name|desc|description|title):[[:space:]]*"[^"]+"/)) {
    name = substr(line, RSTART, RLENGTH); sub(/^[a-z]+:[[:space:]]*"/, "", name); sub(/"$/, "", name)
    emit(sign, name, deleted ? "deleted-test-file" : "removed-table-row")
  }
  else if (match(line, /def test_[A-Za-z0-9_]+/)) { isdecl = 1; emit(sign, substr(line, RSTART + 4, RLENGTH - 4), kind) }
}
END { flush() }
AWK
}

# changed_names <base>: the sign (- removed, + added, ~ added only in a comment, s skipped, S no longer skipped), name, case id and file name of every test name the pull request changes.
changed_names() {
  # The fixture and healthy trees of the architecture hold sample tests, skipped ones among them; they are not read.
  git diff -M -U0 --no-color "$1...HEAD" -- . ':(exclude)architecture/fixtures' ':(exclude)architecture/healthy' 2>/dev/null |
    awk -v q="'" -v codeRe="${code_files}" -v shellRe="${shell_files}" -f <(names_program)
}

# removed_names <base>: the case id and name of every name removed and added back nowhere (a move or a rename keeps its name).
removed_names() {
  local names
  names="$(changed_names "$1")"
  # A name added again is a move; a name that only a comment holds again is a test commented out.
  # A skipped test is reported once, as skipped, whether its line was changed or added; a skip removed again cancels.
  awk -F'\t' 'NR == FNR { if ($1 == "+") added[$2] = 1; else if ($1 == "~") parked[$2] = 1; else if ($1 == "s") skip[$2] = 1; else if ($1 == "S") unskip[$2] = 1; next }
    $1 == "-" && !($2 in added) && !($2 in skip) && !done[$2]++ { print (($2 in parked) ? "commented-out-test" : $3) "\t" $2 "\t" $4 }
    $1 == "s" && !($2 in unskip) && !done[$2]++ { print $3 "\t" $2 "\t" $4 }' <(printf '%s\n' "${names}") <(printf '%s\n' "${names}")
}

# named_in_commits <case> <name> <file> <messages>: a commit names the test, or names the file of a deleted test file.
named_in_commits() {
  grep -qwF -- "$2" <<<"$4" && return 0
  case "$1" in
    deleted-test-file | deleted-shell-test-file) grep -qwF -- "$3" <<<"$4" ;;
    *) return 1 ;;
  esac
}

# Applies to a pull request: ARCH_BASE names the base. A removed name needs a recorded decision:
# a feat!, BREAKING CHANGE or Removes marker in a commit, or a commit that names the test.
base="${ARCH_BASE:-}"
if [ -z "${base}" ]; then
  echo "note [${RULE}]: no ARCH_BASE, so there is no pull request diff to read; the gate runs on pull requests" >&2
else
  removed="$(removed_names "${base}")"
  if [ -n "${removed}" ] && ! arch_has_marker "${base}"; then
    msgs="$(arch_commit_messages "${base}")"
    while IFS=$'\t' read -r kind name filebase; do
      [ -n "${name}" ] || continue
      # tests-no-silent-removal/removal-with-decision: a commit that names the removed test records the decision,
      # and so does one that names the deleted file the test was in.
      named_in_commits "${kind}" "${name}" "${filebase}" "${msgs}" ||
        arch_fail "${kind}" "removes the test '${name}' and no commit says feat!, BREAKING CHANGE, a 'Removes:' line, or names it"
    done <<<"${removed}"
  fi
fi
# tests-no-silent-removal/moved-shell-case: a name added again anywhere in the diff is a move, so removed_names drops it.
arch_done
