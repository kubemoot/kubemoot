#!/usr/bin/env bash
# Rule: tests-are-annotated
# ADL: NEVER [tests-are-annotated] a Java test class has a package-private or public void method that looks like a test (its name holds an underscore or starts with test or should) and carries no @Test, @ParameterizedTest, @RepeatedTest, @TestFactory or @TestTemplate annotation (a lifecycle annotation such as @BeforeEach also counts)
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init tests-are-annotated "${1:-}"
# Engine: awk over each *Test.java, *Tests.java and *IT.java under a src/test directory. A test or
# lifecycle annotation (@Test, @ParameterizedTest, @RepeatedTest, @TestFactory, @TestTemplate, @BeforeEach,
# @AfterEach, @BeforeAll, @AfterAll; others such as @DisplayName do not count) is remembered until the next
# statement or block ends; a package-private or public void method that looks like a test and is reached with
# none remembered is a test JUnit never runs. Methods marked static, final, private or protected are not read.
while IFS= read -r file; do
  hits="$(awk '
    function strip(s) { sub(/^[[:space:]]+/, "", s); sub(/[[:space:]]+$/, "", s); return s }
    # A test annotation, or a lifecycle one (a setup helper is not a test), by its simple or qualified name.
    function runs(s) { return s ~ /^@([A-Za-z0-9_]+[.])*(Test|ParameterizedTest|RepeatedTest|TestFactory|TestTemplate|BeforeEach|AfterEach|BeforeAll|AfterAll)([^A-Za-z0-9_]|$)/ }
    { line = strip($0) }
    line == "" || line ~ /^(\/\/|\/\*|\*)/ { next }
    {
      rest = line
      while (rest ~ /^@/) {
        if (runs(rest)) ann = 1
        # drop the annotation and its arguments, so an inline annotation then a method is read as the method
        if (!match(rest, /^@[A-Za-z0-9_.]+(\([^)]*\))?[[:space:]]*/)) break
        rest = substr(rest, RLENGTH + 1)
      }
      if (rest == "" ) next
      if (rest ~ /^(public +)?void +[A-Za-z0-9_]+ *\(/) {
        name = rest; sub(/ *\(.*$/, "", name); sub(/^.*void +/, "", name)
        if ((name ~ /_/ || name ~ /^(test|should)/) && !ann) print NR ":" name
        ann = 0
      } else if (rest ~ /[;{}]$/) ann = 0
    }' "${file}")"
  while IFS= read -r hit; do
    [ -n "${hit}" ] || continue
    arch_fail "${file#./}:${hit%%:*}: ${hit#*:} looks like a test and has no test annotation, so JUnit never runs it"
  done <<<"${hits}"
done < <(find . -path ./architecture -prune -o -path ./node_modules -prune -o -path ./.git -prune -o \
  -type f \( -name '*Test.java' -o -name '*Tests.java' -o -name '*IT.java' \) -path '*/src/test/*' -print | LC_ALL=C sort)
arch_done
