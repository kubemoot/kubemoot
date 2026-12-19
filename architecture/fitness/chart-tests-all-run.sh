#!/usr/bin/env bash
# Rule: chart-tests-all-run
# ADL: NEVER [chart-tests-all-run] the verify script runs the operator chart render tests from a list kept by hand: it must run every file of the operator chart directory whose name starts with test- and ends in .sh, found by a pattern with a wildcard
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_shell_scripts over the shell scripts of the tree, kept to the lines of scripts/verify.sh, judged with grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init chart-tests-all-run "${1:-}"
verify=scripts/verify.sh
chart_tests=operator/chart/test-

# verify_lines <pattern>: the lines of the verify script that match, as read by the shell-scripts reader.
# Fails when the tree holds no shell script to read.
verify_lines() {
  local lines
  lines="$(arch_read_shell_scripts "$1")" || return 1
  grep -F "./${verify}:" <<<"${lines}" || true
}

# chart-tests-all-run/nothing-read: a tree with no verify script fails with this case alone, and the other cases are not judged.
if [ ! -f "${verify}" ] || ! arch_read_shell_scripts >/dev/null; then
  arch_fail nothing-read "no ${verify} to read, so nothing was checked"
else
  # chart-tests-all-run/hand-kept-list: the path of an operator chart test is followed by something other than a wildcard.
  # chart-tests-all-run/other-chart-named: the pattern names the operator chart directory, so a test of another chart never counts.
  listed="$(verify_lines "${chart_tests}[^*]|${chart_tests}\$")"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail hand-kept-list "${line}"
  done <<<"${listed}"
  # chart-tests-all-run/no-pattern: some line holds the path followed by a wildcard.
  patterned="$(verify_lines "${chart_tests}[*]")"
  [ -n "${patterned}" ] || arch_fail no-pattern "${verify} has no line that runs ${chart_tests}*.sh by a pattern"
fi
arch_done
