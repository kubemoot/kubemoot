#!/usr/bin/env bash
# Runs the shell test scripts of one tier.
#
# A test script declares its tier in a comment line among its first ten lines:
#   # tier: medium   (a few seconds to about a minute)
#   # tier: long     (over a minute, or needs real infrastructure)
# A script with no marker is short. Short tests run on every pull request and every push to
# main; medium and long run in the Staging workflow. Tests are found, not listed, so a new
# test-*.sh or *.test.sh file runs without a workflow change.
#
# Usage: run-shell-tests.sh TIER [TIER...]   (short, medium, long; "list" prints instead of runs)
#        run-shell-tests.sh list TIER...
# Run from the repository root (ROOT overrides it). Exit status: 0 all passed, 1 a test
# failed, 64 a usage error. Tested by test-run-shell-tests.sh.
set -euo pipefail

root="${ROOT:-.}"
# Tests that take arguments or run elsewhere keep their own workflow step.
SKIP='test-osv-ignores.sh'

tier_of() {
  local t
  t="$(head -n 10 "$1" | sed -nE 's/^# tier: *(short|medium|long)\b.*/\1/p' | head -n 1)"
  echo "${t:-short}"
}

# discover: every test script, sorted.
discover() {
  # k8s/tests/test-*.sh are the cluster integration scripts: they need a cluster and are not
  # discovered here.
  (cd "$root" && {
    find .github/scripts harness-shim -maxdepth 1 -type f -name 'test-*.sh'
    find k8s/tests k8s/tests/job -maxdepth 1 -type f -name '*.test.sh'
  } 2>/dev/null | sort -u) | grep -v "/${SKIP}\$" || true
}

# selected TIER...: the scripts whose tier is one of the arguments.
selected() {
  local f t want
  while IFS= read -r f; do
    t="$(tier_of "${root}/${f}")"
    for want in "$@"; do
      if [ "$t" = "$want" ]; then echo "$f"; break; fi
    done
  done < <(discover)
}

main() {
  local mode=run
  if [ "${1:-}" = list ]; then mode=list; shift; fi
  [ "$#" -gt 0 ] || { echo "usage: run-shell-tests.sh [list] TIER..." >&2; exit 64; }
  local t
  for t in "$@"; do
    case "$t" in short | medium | long) ;; *) echo "unknown tier '${t}'" >&2; exit 64 ;; esac
  done
  local files failed=0 f
  files="$(selected "$@")"
  if [ "$mode" = list ]; then
    [ -z "$files" ] || echo "$files"
    exit 0
  fi
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    echo "::group::${f}"
    if ! (cd "$root" && bash "$f"); then
      echo "::error::${f} failed"
      failed=1
    fi
    echo "::endgroup::"
  done <<<"$files"
  exit "$failed"
}

main "$@"
