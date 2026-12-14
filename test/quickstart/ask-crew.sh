#!/usr/bin/env bash
# The quickstart's question and answer check: ask the installed hello crew one question
# through its discussion gateway, check the answer, and check that the scheduler placed
# every model call (check-placement.sh).
#
# Run it after `kubectl kmoot install` on the same cluster. kubectl kmoot install asks nothing unless given
# --ask; this check is the question CI needs: the answer must
# mention EXPECT, and the discussion stream must show each model call placed by the scheduler.
#
# The namespace's door (the Moot's one gateway) is reached through the API server's service
# proxy, so the only credential needed is the kubeconfig already in use.
#
# Usage: ask-crew.sh
# Environment (all optional):
#   CREW           crew to ask (default hello); its namespace is the same
#   QUESTION       what to ask (default: the capital of France)
#   EXPECT         substring the answer must contain, case-insensitive (default: Paris; empty: none)
#   ASK_TIMEOUT    safety net for the discussion (default 15m)
# Sourced (by the tests), it defines the functions only. Needs kubectl and python3.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CREW="${CREW:-hello}"
QUESTION="${QUESTION:-What is the capital of France? Answer in one sentence.}"
EXPECT="${EXPECT-Paris}"
ASK_TIMEOUT="${ASK_TIMEOUT:-15m}"

# synthesis STREAM_FILE: print the synthesis of a discussion stream (server-sent events, one
# JSON object per "data:" line); the phase events go to stderr. Fails on an error event.
synthesis() {
  python3 -I -c '
import json, sys
answer = ""
for line in open(sys.argv[1], encoding="utf-8"):
    if not line.startswith("data:"):
        continue
    event = json.loads(line[5:])
    kind = event.get("type")
    if kind == "synthesis":
        answer = event.get("content", "")
    elif kind == "error":
        sys.exit("discussion error: " + event.get("error", line.strip()))
    elif kind == "phase":
        print("  " + event.get("agent", "") + " " + event.get("status", "") + " " + event.get("signal", ""), file=sys.stderr)
print(answer)
' "$1"
}

# check_answer ANSWER EXPECT: succeed when the answer exists, is not the gateway's refusal and
# mentions EXPECT (an empty EXPECT asks for nothing more).
check_answer() {
  local answer="$1" expect="$2"
  [ -n "$answer" ] || { echo "ask-crew: no synthesis received" >&2; return 1; }
  case "$answer" in
    "The discussion could not be started"*) echo "ask-crew: gateway could not start the discussion" >&2; return 1 ;;
  esac
  if [ -n "$expect" ] && ! printf '%s' "$answer" | grep -qi -- "$expect"; then
    echo "ask-crew: answer does not mention '$expect'" >&2; return 1
  fi
}

# make_workdir sets the script-wide work directory and removes it when the script exits.
# It is not local to main: the EXIT trap runs after main returns, under set -u.
work=""
make_workdir() {
  work="$(mktemp -d)"
  trap 'rm -rf "$work"' EXIT
}

main() {
  command -v kubectl >/dev/null 2>&1 || { echo "ask-crew: missing tool: kubectl" >&2; exit 2; }
  command -v python3 >/dev/null 2>&1 || { echo "ask-crew: missing tool: python3" >&2; exit 2; }
  local proxy body conversation answer
  make_workdir
  echo "== Ask: $QUESTION =="
  proxy="/api/v1/namespaces/$CREW/services/moot-door:80/proxy/api/v1/discussions/$CREW"
  body="$(python3 -I -c 'import json,sys; print(json.dumps({"message": sys.argv[1]}))' "$QUESTION")"
  conversation="$(printf '%s' "$body" | kubectl create --raw "$proxy" -f - \
    | python3 -I -c 'import json,sys; print(json.load(sys.stdin)["conversationId"])')"
  echo "conversation $conversation started; streaming until synthesis"
  # The stream closes on "done", so kubectl returns it whole. Capture it first so a transport
  # failure is reported as such, not as a missing synthesis.
  if ! timeout "$ASK_TIMEOUT" kubectl get --raw "$proxy/$conversation/stream" > "$work/stream"; then
    echo "ask-crew: could not read the discussion stream (gateway unreachable or ASK_TIMEOUT hit)" >&2; exit 1
  fi
  answer="$(synthesis "$work/stream")"
  printf '\n--- answer ---\n%s\n--------------\n' "$answer"
  check_answer "$answer" "$EXPECT" || exit 1
  # The answer must have been placed: every model call names the server the scheduler chose and why.
  echo "placement of each model call:"
  "$HERE/check-placement.sh" "$work/stream"
  echo "ask-crew: PASS"
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
