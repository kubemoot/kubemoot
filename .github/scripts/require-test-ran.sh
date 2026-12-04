#!/usr/bin/env bash
# Fails unless a JUnit XML report shows its test ran: at least one test, none skipped, none failed.
# A test that skips itself when its infrastructure is missing (a database, a login) leaves a green
# build that proved nothing; a job that must run it calls this on the report afterwards.
#
# Usage: require-test-ran.sh REPORT.xml    (exit 0 = it ran, 1 = it did not, 64 = usage)
# Tested by test-require-test-ran.sh.
set -euo pipefail

if [ "$#" -ne 1 ]; then
  echo "usage: require-test-ran.sh REPORT.xml" >&2
  exit 64
fi
report="$1"
if [ ! -s "${report}" ]; then
  echo "FAIL: ${report} does not exist or is empty, so the test did not run" >&2
  exit 1
fi
# The attributes of the first <testsuite> element: tests, skipped, failures, errors.
suite="$(grep -m1 -o '<testsuite [^>]*>' "${report}" || true)"
attr() { sed -nE "s/.* $1=\"([0-9]+)\".*/\1/p" <<<"${suite}"; }
tests="$(attr tests)" skipped="$(attr skipped)" failures="$(attr failures)" errors="$(attr errors)"
if [ -z "${tests}" ]; then
  echo "FAIL: ${report} has no <testsuite> with a test count" >&2
  exit 1
fi
if [ "${tests}" -lt 1 ] || [ "${skipped:-0}" -gt 0 ] || [ "${failures:-0}" -gt 0 ] || [ "${errors:-0}" -gt 0 ]; then
  echo "FAIL: ${report}: tests=${tests} skipped=${skipped:-0} failures=${failures:-0} errors=${errors:-0}; the test must run and pass" >&2
  exit 1
fi
echo "ok: ${report}: ${tests} test(s) ran"
