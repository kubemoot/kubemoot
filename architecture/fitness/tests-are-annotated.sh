#!/usr/bin/env bash
# Rule: tests-are-annotated
# ADL: NEVER [tests-are-annotated] a Java test class has a package-private or public void method that looks like a test (its name holds an underscore or starts with test or should) and carries no @Test, @ParameterizedTest, @RepeatedTest, @TestFactory or @TestTemplate annotation (a lifecycle annotation such as @BeforeEach also counts)
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: awk over each *Test.java, *Tests.java and *IT.java under a src/test directory; it reads annotations with their arguments, however many lines they span.
set -uo pipefail
# shellcheck source=lib/lib.sh
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init tests-are-annotated "${1:-}"

# The awk reads one file and prints "line:case:name" for each method JUnit never runs. A test or lifecycle
# annotation (@Test, @ParameterizedTest, @RepeatedTest, @TestFactory, @TestTemplate, @BeforeEach, @AfterEach,
# @BeforeAll, @AfterAll; others such as @DisplayName do not count) is remembered until the next statement or
# block ends. An annotation's arguments are skipped by balancing their parentheses over as many lines as they
# span, so a long multi-line @ValueSource under @ParameterizedTest does not end the annotation run.
# Methods marked static, final, private or protected are not read.
scan_file() {
  awk '
    function strip(s) { sub(/^[[:space:]]+/, "", s); sub(/[[:space:]]+$/, "", s); return s }
    # A test annotation, or a lifecycle one (a setup helper is not a test), by its simple or qualified name.
    function runs(s) { return s ~ /^@([A-Za-z0-9_]+[.])*(Test|ParameterizedTest|RepeatedTest|TestFactory|TestTemplate|BeforeEach|AfterEach|BeforeAll|AfterAll)([^A-Za-z0-9_]|$)/ }
    # Scan s from position i, balancing parentheses (depth, kept between lines) and skipping string literals;
    # return the position after the closing parenthesis, or past the end while the arguments stay open.
    function scan(s, i,   n, c) {
      n = length(s)
      for (; i <= n; i++) {
        c = substr(s, i, 1)
        if (inq) { if (c == "\\") i++; else if (c == "\"") inq = 0; continue }
        if (c == "\"") inq = 1
        else if (c == "(") depth++
        else if (c == ")" && --depth == 0) return i + 1
      }
      return n + 1
    }
    # Drop one leading annotation with its arguments; depth stays above 0 when the arguments continue on the next line.
    function drop(s,   i) {
      match(s, /^@[A-Za-z0-9_.]+[[:space:]]*/)
      i = RLENGTH + 1
      if (substr(s, i, 1) != "(") return substr(s, i)
      depth = 0; inq = 0
      i = scan(s, i)
      return substr(s, i)
    }
    # The cases of a method that carries no test annotation.
    function report(name, nm,   looks, pre) {
      looks = (name ~ /_/); pre = (name ~ /^(test|should)/)
      if (!looks && !pre) return
      if (own) print nm ":display-name-only:" name
      else if (prev) print nm ":annotation-on-a-field:" name
      else {
        if (looks) print nm ":no-annotation:" name
        if (pre) print nm ":test-prefix:" name
      }
    }
    { line = strip($0) }
    line == "" || line ~ /^(\/\/|\/\*|\*)/ { next }
    {
      rest = line
      if (depth > 0) {
        rest = strip(substr(line, scan(line, 1)))
        if (depth > 0 || rest == "") next
      }
      while (rest ~ /^@/) {
        own = 1
        if (runs(rest)) ann = 1
        rest = drop(rest)
        if (depth > 0) next
      }
      if (rest == "") next
      if (rest ~ /^(public +)?void +[A-Za-z0-9_]+ *\(/) {
        name = rest; sub(/ *\(.*$/, "", name); sub(/^.*void +/, "", name)
        if (!ann) report(name, NR)
        ann = 0; own = 0; prev = 0
      } else if (rest ~ /[;{}]$/) { prev = own; ann = 0; own = 0 }
    }' "$1"
}

findings=""
while IFS= read -r file; do
  hits="$(scan_file "${file}")"
  while IFS=: read -r line case name; do
    [ -n "${name}" ] && findings+="${file#./}"$'\t'"${line}"$'\t'"${case}"$'\t'"${name}"$'\n'
  done <<<"${hits}"
done < <(find . -path ./architecture -prune -o -path ./node_modules -prune -o -path ./.git -prune -o \
  -type f \( -name '*Test.java' -o -name '*Tests.java' -o -name '*IT.java' \) -path '*/src/test/*' -print | LC_ALL=C sort)

# report_case <case> <what is wrong>: one failure for each finding of the case.
report_case() {
  local file line case name
  while IFS=$'\t' read -r file line case name; do
    [ "${case}" = "$1" ] && arch_fail "$1" "${file}:${line}: ${name} $2"
  done <<<"${findings}"
}

# [tests-are-annotated/no-annotation]
report_case no-annotation "has an underscore in its name, no annotation of its own and none above it, so JUnit never runs it"
# [tests-are-annotated/test-prefix]
report_case test-prefix "starts with test or should, has no annotation of its own and none above it, so JUnit never runs it"
# [tests-are-annotated/display-name-only]
report_case display-name-only "looks like a test and carries annotations, none of them a test or lifecycle annotation, so JUnit never runs it"
# [tests-are-annotated/annotation-on-a-field]
report_case annotation-on-a-field "looks like a test and has no annotation of its own: the annotation above belongs to a field or an earlier statement"
# [tests-are-annotated/annotation-above-long-source] is an ASSERT case, an allowance: a test or lifecycle annotation
# followed by other annotations, however many lines their arguments span, still counts. It is honored in the awk above,
# where the arguments are skipped by balancing parentheses, so no finding is ever reported for it.
arch_done
