#!/usr/bin/env bash
# tier: short
# Tests for the pure helpers in lib-ask.sh.
# Usage: bash k8s/tests/ask.test.sh   (exit 0 = all passed)
set -euo pipefail

# shellcheck source=k8s/tests/lib-ask.sh
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib-ask.sh"
failures=0
check() {
  local name="$1" want="$2" got="$3"
  if [ "$want" = "$got" ]; then
    echo "ok   ${name}"
  else
    echo "FAIL ${name}: want [${want}] got [${got}]"
    failures=$((failures + 1))
  fi
}

ready() { printf '{"metadata":{"namespace":"%s","name":"%s"},"status":{"phase":"%s"}}' "$1" "$2" "${3:-Ready}"; }
agent() { # namespace crew role channels-json
  printf '{"metadata":{"namespace":"%s","ownerReferences":[{"kind":"Crew","name":"%s"}]},"spec":{"discussRole":"%s","discussChannels":%s}}' "$1" "$2" "$3" "$4"
}
crews="{\"items\":[$(ready a x Degraded),$(ready grade g),$(ready pilot p),$(ready other o)]}"
agents_file=$(mktemp)
printf '{"items":[%s,%s,%s,%s]}' \
  "$(agent grade g coordinator '[]')" "$(agent pilot p coordinator '["kubernetes","general"]')" \
  "$(agent other o tooler '["general"]')" "$(agent a x coordinator '["general"]')" >"$agents_file"
check "crew without discussion channels is skipped" "pilot p" "$(printf '%s' "$crews" | first_discussion_crew "$agents_file")"
printf '{"items":[%s]}' "$(agent grade g coordinator '["library"]')" >"$agents_file"
check "no crew when no coordinator has the general channel" "" "$(printf '%s' "$crews" | first_discussion_crew "$agents_file")"
printf '{"items":[]}' >"$agents_file"
check "no crew when there are no agents" "" "$(printf '%s' "$crews" | first_discussion_crew "$agents_file")"
printf '%s' "$crews" >"$agents_file.crews"
check "SMOKE_CREW is honored" "ns1 c1" "$(SMOKE_CREW=ns1/c1 pick_crew "$agents_file.crews" "$agents_file")"
check "SMOKE_CREW unset uses the rule" "" "$(unset SMOKE_CREW; pick_crew "$agents_file.crews" "$agents_file")"
rm -f "$agents_file.crews"
check "request body carries the question" 'say "hi"' "$(door_body 'say "hi"' | jq -r .message)"
check "conversation id is read from the door's reply" "c-1" "$(printf '{"conversationId":"c-1"}' | door_conversation_id)"
check "no conversation id in a reply without one" "" "$(printf '{"error":"x"}' | door_conversation_id)"

work=$(mktemp -d)
trap 'rm -rf "$work" "$agents_file"' EXIT
stream() { printf '%s\n' "$2" | sed 's/^/data: /' >"$work/$1"; }
stream plain '{"type":"phase","agent":"coord","status":"x","signal":"agree"}
{"type":"synthesis","content":"Paris is the capital."}
{"type":"done"}'
check "synthesis read" "Paris is the capital." "$(synthesis "$work/plain" 2>/dev/null)"
check "phase events go to stderr" "  coord x agree" "$(synthesis "$work/plain" 2>&1 >/dev/null)"
stream none '{"type":"done"}'
check "no synthesis is empty" "" "$(synthesis "$work/none" 2>/dev/null)"
stream errored '{"type":"error","error":"model down"}'
synthesis "$work/errored" >/dev/null 2>&1 && r=0 || r=$?
check "an error event fails" "1" "$([ "$r" -ne 0 ] && echo 1 || echo 0)"
printf 'noise line\ndata: {"type":"synthesis","content":"first"}\ndata: {"type":"synthesis","content":"last\\nline two"}\n' >"$work/two"
check "the last synthesis wins, non-data lines ignored, lines kept" "last
line two" "$(synthesis "$work/two" 2>/dev/null)"

verdict() { if check_answer "$@" 2>/dev/null; then echo pass; else echo fail; fi; }
check "answer mentioning the expected text passes" pass "$(verdict "Paris." Paris)"
check "match ignores case" pass "$(verdict "paris, France" Paris)"
check "wrong answer refused" fail "$(verdict "Lyon." Paris)"
check "empty answer refused" fail "$(verdict "" "")"
check "gateway refusal refused" fail "$(verdict "The discussion could not be started: x" "")"
check "empty EXPECT asks nothing more" pass "$(verdict "anything" "")"

# door_ask_https with fake curl: the first call takes the question, the second reads the stream.
printf 'tok' >"$work/token"
printf 'ca' >"$work/ca"
curl() {
  case "$*" in
    *"/stream"*) [ "$STREAM_RC" = 0 ] || return 22; cat "$work/plain" ;;
    *) printf '%s' "$REPLY_BODY"; return "$ASK_RC" ;;
  esac
}
REPLY_BODY='{"conversationId":"c-1"}' ASK_RC=0 STREAM_RC=0
check "the door's answer is returned" "Paris is the capital." "$(door_ask_https ns1 c1 "$work/ca" "$work/token" 5 2>/dev/null)"
REPLY_BODY='{"conversationId":"c-1"}' ASK_RC=22 STREAM_RC=0
door_ask_https ns1 c1 "$work/ca" "$work/token" 5 >/dev/null 2>&1 && r=pass || r=fail
check "a refused question fails" fail "$r"
REPLY_BODY='{}' ASK_RC=0 STREAM_RC=0
door_ask_https ns1 c1 "$work/ca" "$work/token" 5 >/dev/null 2>&1 && r=pass || r=fail
check "a reply with no conversation id fails" fail "$r"
REPLY_BODY='{"conversationId":"c-1"}' ASK_RC=0 STREAM_RC=1
door_ask_https ns1 c1 "$work/ca" "$work/token" 5 >/dev/null 2>&1 && r=pass || r=fail
check "a stream that cannot be read fails" fail "$r"
unset -f curl

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
