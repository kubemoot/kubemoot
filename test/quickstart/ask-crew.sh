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
# Sourced (by the tests), it defines the functions only. Needs kubectl and jq, and python3 for check-placement.sh.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# The request, the stream reader and the answer check are the smoke test's too (k8s/tests/lib-ask.sh).
# shellcheck source-path=SCRIPTDIR source=../../k8s/tests/lib-ask.sh
source "$HERE/../../k8s/tests/lib-ask.sh"
CREW="${CREW:-hello}"
QUESTION="${QUESTION:-What is the capital of France? Answer in one sentence.}"
EXPECT="${EXPECT-Paris}"
ASK_TIMEOUT="${ASK_TIMEOUT:-15m}"

# make_workdir sets the script-wide work directory and removes it when the script exits.
# It is not local to main: the EXIT trap runs after main returns, under set -u.
work=""
make_workdir() {
  work="$(mktemp -d)"
  trap 'rm -rf "$work"' EXIT
}

main() {
  command -v kubectl >/dev/null 2>&1 || { echo "ask-crew: missing tool: kubectl" >&2; exit 2; }
  command -v jq >/dev/null 2>&1 || { echo "ask-crew: missing tool: jq" >&2; exit 2; }
  # python3 is for check-placement.sh, which this script runs below.
  command -v python3 >/dev/null 2>&1 || { echo "ask-crew: missing tool: python3" >&2; exit 2; }
  local proxy body conversation answer
  make_workdir
  echo "== Ask: $QUESTION =="
  proxy="/api/v1/namespaces/$CREW/services/moot-door:80/proxy/api/v1/discussions/$CREW"
  body="$(door_body "$QUESTION")"
  conversation="$(printf '%s' "$body" | kubectl create --raw "$proxy" -f - | door_conversation_id)"
  [ -n "$conversation" ] || { echo "ask-crew: the door gave no conversation id" >&2; exit 1; }
  echo "conversation $conversation started; streaming until synthesis"
  # The stream closes on "done", so kubectl returns it whole. Capture it first so a transport
  # failure is reported as such, not as a missing synthesis.
  if ! timeout "$ASK_TIMEOUT" kubectl get --raw "$proxy/$conversation/stream" > "$work/stream"; then
    echo "ask-crew: could not read the discussion stream (gateway unreachable or ASK_TIMEOUT hit)" >&2; exit 1
  fi
  answer="$(synthesis "$work/stream")"
  printf '\n--- answer ---\n%s\n--------------\n' "$answer"
  check_answer "$answer" "$EXPECT" ask-crew || exit 1
  # The answer must have been placed: every model call names the server the scheduler chose and why.
  echo "placement of each model call:"
  "$HERE/check-placement.sh" "$work/stream"
  echo "ask-crew: PASS"
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
