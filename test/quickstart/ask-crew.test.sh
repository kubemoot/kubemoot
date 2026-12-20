#!/usr/bin/env bash
# Tests for ask-crew.sh: the synthesis is read from a fake discussion stream, and the answer
# check passes only for a real answer that mentions what was expected.
# Usage: bash test/quickstart/ask-crew.test.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=ask-crew.sh
source "$here/ask-crew.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0

ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; failures=$((failures + 1)); }
# expect_ok NAME CMD...: the command succeeds. expect_fail NAME CMD...: it fails.
expect_ok() { local n="$1"; shift; if "$@" 2>/dev/null; then ok "$n"; else bad "$n"; fi; }
expect_fail() { local n="$1"; shift; if "$@" >/dev/null 2>&1; then bad "$n"; else ok "$n"; fi; }
# synthesis_is NAME FILE WANT: the synthesis of the stream FILE is WANT.
synthesis_is() { [ "$(synthesis "$work/$2" 2>/dev/null)" = "$3" ]; }

stream() { printf '%s\n' "$2" | sed 's/^/data: /' >"$work/$1"; }

stream plain '{"type":"phase","agent":"coord","status":"x","signal":"agree"}
{"type":"synthesis","content":"Paris is the capital."}
{"type":"done"}'
expect_ok "synthesis read" synthesis_is x plain "Paris is the capital."

stream none '{"type":"done"}'
expect_ok "no synthesis is empty" synthesis_is x none ""

stream errored '{"type":"error","error":"model down"}'
expect_fail "error event fails" synthesis "$work/errored"

printf 'noise line\ndata: {"type":"synthesis","content":"first"}\ndata: {"type":"synthesis","content":"last"}\n' >"$work/two"
expect_ok "the last synthesis wins, non-data lines ignored" synthesis_is x two "last"

expect_ok "mentions expected" check_answer "Paris." Paris ask-crew
expect_ok "match ignores case" check_answer "paris, France" Paris ask-crew
expect_fail "wrong answer refused" check_answer "Lyon." Paris ask-crew
expect_fail "empty answer refused" check_answer "" Paris ask-crew
expect_fail "gateway refusal refused" check_answer "The discussion could not be started: x" "" ask-crew
expect_ok "empty EXPECT asks nothing more" check_answer "anything" "" ask-crew

# The messages are the ones the quickstart has always printed.
msg() { "$@" 2>"$work/err" >/dev/null || true; cat "$work/err"; }
[ "$(msg check_answer "" Paris ask-crew)" = "ask-crew: no synthesis received" ] && ok "no synthesis message" || bad "no synthesis message"
[ "$(msg check_answer "The discussion could not be started: x" "" ask-crew)" = "ask-crew: gateway could not start the discussion" ] && ok "refusal message" || bad "refusal message"
[ "$(msg check_answer "Lyon." Paris ask-crew)" = "ask-crew: answer does not mention 'Paris'" ] && ok "mismatch message" || bad "mismatch message"
[ "$(msg synthesis "$work/errored")" = "discussion error: model down" ] && ok "error event message" || bad "error event message: $(msg synthesis "$work/errored")"
stream bare '{"type":"error"}'
[ "$(msg synthesis "$work/bare")" = 'discussion error: data: {"type":"error"}' ] && ok "error event without a message prints its line" || bad "bare error message: $(msg synthesis "$work/bare")"
synthesis "$work/errored" >/dev/null 2>&1 && bad "error event returns 1" || ok "error event returns 1"
[ "$(msg synthesis "$work/plain")" = "  coord x agree" ] && ok "phase lines go to stderr" || bad "phase lines go to stderr"

# The work directory outlives main: exiting after main returns succeeds under set -u and removes it.
dir="$(bash -euo pipefail -c 'source "$1"; f() { make_workdir; }; f; echo "$work"' _ "$here/ask-crew.sh")" && rc=0 || rc=$?
[ "$rc" -eq 0 ] || { echo "FAIL exiting after the work directory is made: rc=$rc"; failures=$((failures + 1)); }
[ -n "$dir" ] && [ ! -e "$dir" ] || { echo "FAIL the work directory is made and removed at exit"; failures=$((failures + 1)); }

if [ "$failures" -eq 0 ]; then echo "all passed"; else echo "$failures failed"; exit 1; fi
