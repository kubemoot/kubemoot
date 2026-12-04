#!/usr/bin/env bash
# Tests of require-test-ran.sh: it must pass a test that ran and fail one that was skipped, failed,
# missing or empty, which is how a green Gradle build that ran nothing is caught.
set -uo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
guard="${here}/require-test-ran.sh"
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT
fails=0 n=0

report() { # file tests skipped failures errors
  printf '<?xml version="1.0" encoding="UTF-8"?>\n<testsuite name="x.PgVectorStoreStartupTest" tests="%s" skipped="%s" failures="%s" errors="%s" timestamp="t" hostname="h" time="1.2">\n<testcase name="a" classname="x"/>\n</testsuite>\n' "$2" "$3" "$4" "$5" >"$1"
}
expect() { # name want(0|1) command...
  local name="$1" want="$2"
  shift 2
  n=$((n + 1))
  "$@" >"${work}/out" 2>&1
  got=$?
  if [ "${got}" -eq "${want}" ]; then echo "ok   ${name}"; else
    echo "FAIL ${name}: want exit ${want}, got ${got}" >&2; sed 's/^/       /' "${work}/out" >&2; fails=$((fails + 1)); fi
}

report "${work}/ran.xml" 1 0 0 0
expect "a test that ran passes" 0 bash "${guard}" "${work}/ran.xml"
report "${work}/skipped.xml" 1 1 0 0
expect "a skipped test fails" 1 bash "${guard}" "${work}/skipped.xml"
report "${work}/none.xml" 0 0 0 0
expect "a report with no tests fails" 1 bash "${guard}" "${work}/none.xml"
report "${work}/failed.xml" 1 0 1 0
expect "a failed test fails" 1 bash "${guard}" "${work}/failed.xml"
report "${work}/errored.xml" 1 0 0 1
expect "an errored test fails" 1 bash "${guard}" "${work}/errored.xml"
expect "a missing report fails" 1 bash "${guard}" "${work}/absent.xml"
: >"${work}/empty.xml"
expect "an empty report fails" 1 bash "${guard}" "${work}/empty.xml"
echo "not xml" >"${work}/junk.xml"
expect "a report that is not a test report fails" 1 bash "${guard}" "${work}/junk.xml"
expect "no argument is a usage error" 64 bash "${guard}"

if [ "${fails}" -gt 0 ]; then echo "test-require-test-ran: ${fails} of ${n} cases failed" >&2; exit 1; fi
echo "test-require-test-ran: all ${n} cases behaved"
