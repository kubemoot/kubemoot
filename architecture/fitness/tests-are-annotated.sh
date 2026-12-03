#!/usr/bin/env bash
# Rule: tests-are-annotated
# ADL: NEVER [tests-are-annotated] a Java test class has a package-private or public void method that looks like a test (its name holds an underscore or starts with test or should) and carries no @Test, @ParameterizedTest, @RepeatedTest or @TestFactory annotation
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init tests-are-annotated "${1:-}"
# Engine: awk over each *Test.java, *Tests.java and *IT.java under a src/test directory. An annotation
# line (starting with @) is remembered until the next statement or block ends; a void method that
# looks like a test and is reached with none remembered is a test JUnit never runs.
while IFS= read -r file; do
  hits="$(awk '
    function strip(s) { sub(/^[[:space:]]+/, "", s); sub(/[[:space:]]+$/, "", s); return s }
    { line = strip($0) }
    line == "" || line ~ /^(\/\/|\/\*|\*)/ { next }
    line ~ /^@/ && line !~ /void / { ann = 1; next }
    {
      if (match(line, /^(public +)?void +[A-Za-z0-9_]+ *\(/) || match(line, /^@[A-Za-z0-9_.()", =]+ +(public +)?void +[A-Za-z0-9_]+ *\(/)) {
        decl = substr(line, RSTART, RLENGTH); inline = (line ~ /^@(Test|ParameterizedTest|RepeatedTest|TestFactory)([^A-Za-z]|$)/)
        name = decl; sub(/ *\($/, "", name); sub(/^.*void +/, "", name)
        if (name ~ /_/ || name ~ /^(test|should)/) {
          if (!ann && !inline) print NR ":" name
        }
        ann = 0
      } else if (line ~ /[;{}]$/) ann = 0
    }' "${file}")"
  while IFS= read -r hit; do
    [ -n "${hit}" ] || continue
    arch_fail "${file#./}:${hit%%:*}: ${hit#*:} looks like a test and has no test annotation, so JUnit never runs it"
  done <<<"${hits}"
done < <(find . -path ./architecture -prune -o -path ./node_modules -prune -o -path ./.git -prune -o \
  -type f \( -name '*Test.java' -o -name '*Tests.java' -o -name '*IT.java' \) -path '*/src/test/*' -print | LC_ALL=C sort)
arch_done
