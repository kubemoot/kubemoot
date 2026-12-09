#!/usr/bin/env bash
# Tests for check-placement.sh with fake discussion streams: it passes when every placed call
# names a server and a real pick reason, and fails when none is reported, a server is missing or
# a reason says static.
# Usage: bash test/quickstart/check-placement.test.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0

# stream NAME BODY: writes a stream file, one event per line of BODY.
stream() { printf '%s\n' "$2" | sed 's/^/data: /' >"$work/$1"; }
# expect NAME WANT_RC WANT_TEXT: runs the check on the stream NAME.
expect() {
  local out rc=0
  out="$(bash "$here/check-placement.sh" "$work/$1" 2>&1)" || rc=$?
  if [ "$rc" = "$2" ] && grep -qF -- "$3" <<<"$out"; then echo "ok   $1"; else
    echo "FAIL $1: want rc=$2 and '$3', got rc=$rc:"; printf '     %s\n' "${out//$'\n'/$'\n     '}"; failures=$((failures + 1))
  fi
}

done_with() { printf '{"type":"done","receipt":{"calls":[%s]}}' "$1"; }
call() { printf '{"model":"qwen2.5:1.5b","server":"%s","policy":"learned","reason":"%s"}' "$1" "$2"; }

stream receipt-ok "$(done_with "$(call ollama-local 'predicted 2.9s (wait 0.0, load 0.0)')")"
expect receipt-ok 0 "placed coordinator qwen2.5:1.5b on ollama-local"

stream finding-ok '{"type":"finding","agent":"helper","signal":"agree","signalMeta":{"placementCalls":[{"model":"m","server":"s1","policy":"algorithm","reason":"warm"}]}}'
expect finding-ok 0 "placed helper m on s1 (algorithm): warm"

stream both-ok '{"type":"synthesis","content":"Paris"}
{"type":"finding","agent":"a","signalMeta":{"placementCalls":[{"model":"m","server":"s1","reason":"warm"}]}}
{"type":"done","receipt":{"calls":[{"agent":"coordinator","model":"m","server":"s1","reason":"warm"}]}}'
expect both-ok 0 "placement: 2 call(s)"

stream none '{"type":"synthesis","content":"Paris"}
{"type":"done"}'
expect none 1 "no model call reports a placement"

stream done-without-calls '{"type":"done","receipt":{"calls":[]}}'
expect done-without-calls 1 "no model call reports a placement"

stream no-server "$(done_with "$(call '' 'warm')")"
expect no-server 1 "the call names no server"

stream static-reason "$(done_with "$(call ollama-local 'static fallback (readiness unknown)')")"
expect static-reason 1 "the scheduler did not place the call"

stream static-upper "$(done_with "$(call ollama-local 'Static pick')")"
expect static-upper 1 "the scheduler did not place the call"

stream one-bad-of-two "$(done_with "$(call ollama-local 'warm'),$(call ollama-local 'static fallback')")"
expect one-bad-of-two 1 "the scheduler did not place the call"

stream degraded "$(done_with "$(call ollama-local 'placement service unavailable (degraded): connection refused; used the declared server')")"
expect degraded 1 "the scheduler did not place the call"

stream unavailable "$(done_with "$(call ollama-local 'Placement Unavailable')")"
expect unavailable 1 "the scheduler did not place the call"

stream bound "$(done_with "$(call ollama-local 'bound: placement service not reachable')")"
expect bound 1 "the scheduler did not place the call"

stream bound-inside-ok "$(done_with "$(call ollama-local 'warm; the model is bound to slot 1')")"
expect bound-inside-ok 0 "placement: 1 call(s)"

printf 'data: not json\n' >"$work/not-json"
expect not-json 1 "not JSON"

printf ': comment\nevent: x\n' >"$work/no-data"
expect no-data 1 "no model call reports a placement"

# A missing file or no argument is a usage error, never a pass.
rc=0; bash "$here/check-placement.sh" "$work/absent" >/dev/null 2>&1 || rc=$?
if [ "$rc" = 2 ]; then echo "ok   missing file"; else echo "FAIL missing file: rc=$rc"; failures=$((failures + 1)); fi
rc=0; bash "$here/check-placement.sh" >/dev/null 2>&1 || rc=$?
if [ "$rc" = 2 ]; then echo "ok   no argument"; else echo "FAIL no argument: rc=$rc"; failures=$((failures + 1)); fi

[ "$failures" -eq 0 ] || { echo "$failures failed"; exit 1; }
echo "all passed"
