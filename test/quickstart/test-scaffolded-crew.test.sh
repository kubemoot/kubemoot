#!/usr/bin/env bash
# Tests for pods, crew_state, gateway_state and check_answer in test-scaffolded-crew.sh, with kubectl
# stubbed by a shell function.
# Usage: bash test/quickstart/test-scaffolded-crew.test.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=test-scaffolded-crew.sh
source "$here/test-scaffolded-crew.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0

check() {
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi
}

# kubectl stub: pods come from $PODS; the crew's phase and capacity from $PHASE and $CAPACITY.
kubectl() {
  case "$*" in
    "get mcpservers"*) printf '%s' "$SERVERS" ;;
    "get mcpgateways"*) printf '%s' "$GATEWAYS" ;;
    "get pods"*) # shellcheck disable=SC2086 # PODS is a word list
      printf 'pod/%s\n' $PODS ;;
    *"jsonpath={.status.phase}"*) printf '%s' "$PHASE" ;;
    *"CapacityAvailable"*) printf '%s' "$CAPACITY" ;;
    "get deployments"*) # shellcheck disable=SC2086 # DEPLOYS is a word list
      printf 'deployment.apps/%s\n' $DEPLOYS ;;
    "rollout status"*) echo "$*" >>"$work/rollouts.txt"; case "$3" in *"$STUCK") return 1 ;; esac ;;
  esac
}
NS=crew-starter-guide CREW=starter-guide
NSLIST="$work/ns.txt"
IDX=crew-starter-guide-resumes-indexer-t5frjd-56j7x QRY=crew-starter-guide-query-6679ffc554-9j5zc

PODS="starter-guide-coordinator-5d8f7c9b6-x2k4p starter-guide-workloads-7c6d9f8b5d-abcde starter-guide-discussion-0"
check "pods lists every pod by full name" \
  "starter-guide-coordinator-5d8f7c9b6-x2k4p starter-guide-discussion-0 starter-guide-workloads-7c6d9f8b5d-abcde" \
  "$(pods | paste -sd' ')"
PODS="${IDX} starter-guide-discussion-0"
check "pods lists a Completed Job pod, which is real" \
  "${IDX} starter-guide-discussion-0" "$(pods | paste -sd' ')"

PHASE=Ready CAPACITY=True;  check "Ready with capacity is ready" true "$(crew_state)"
PHASE=Ready CAPACITY=False; check "Ready without capacity is not ready" false "$(crew_state)"
PHASE=WaitingForCapacity CAPACITY=False; check "WaitingForCapacity is not ready" false "$(crew_state)"
PHASE=Pending CAPACITY=;    check "Pending is not ready" false "$(crew_state)"
PHASE=Ready CAPACITY=;      check "Ready before the capacity condition exists is not ready" false "$(crew_state)"

SERVERS="k8s-mcp=pods_list" GATEWAYS="true:k8s-mcp,"
check "a Ready gateway with the tools recorded serves" true "$(gateway_state)"
GATEWAYS="false:k8s-mcp,"; check "a gateway that is not Ready does not serve" false "$(gateway_state)"
GATEWAYS="true:";          check "a gateway with no server registered does not serve" false "$(gateway_state)"
GATEWAYS="true:core-mcp,"; check "a core server does not stand in for the namespace's server" false "$(gateway_state)"
GATEWAYS="true:k8s-mcp-2,"; check "a longer name is not the server's name" false "$(gateway_state)"
GATEWAYS="";               check "no gateway does not serve" false "$(gateway_state)"
GATEWAYS="true:k8s-mcp," SERVERS="k8s-mcp="; check "a server with no tools recorded is waited on" false "$(gateway_state)"
SERVERS="";                check "no tool server does not serve" false "$(gateway_state)"
SERVERS=$'a=x\nb=y' GATEWAYS="true:a,core,"; check "every server must be registered" false "$(gateway_state)"
GATEWAYS="true:core,b,a,"; check "every server registered serves, beside a core server" true "$(gateway_state)"

status() { if "$@" >/dev/null 2>&1; then echo pass; else echo fail; fi; }
DEPLOYS="moot-door starter-guide-coordinator" STUCK=none
check "a finished rollout of every deployment is a pass" pass "$(status wait_for_rollouts)"
check "every deployment's rollout is waited on" 2 "$(grep -c '^rollout status deployment.apps/' "$work/rollouts.txt")"
STUCK=starter-guide-coordinator
check "a rollout that does not finish fails" fail "$(status wait_for_rollouts)"

printf 'starter-guide-coordinator-5d8f7c9b6-x2k4p\nstarter-guide-workloads-7c6d9f8b5d-abcde\n' > "$work/p.txt"
ANSWER="$work/a.txt"
answer() { printf '%s\n' "$1" > "$ANSWER"; }

answer "Two pods run: starter-guide-coordinator-5d8f7c9b6-x2k4p and starter-guide-workloads-7c6d9f8b5d-abcde."
check "every real pod by full name passes" pass "$(status check_answer "$ANSWER" "$work/p.txt")"
answer "Running: STARTER-GUIDE-COORDINATOR-5D8F7C9B6-X2K4P (Running)."
check "one real pod by full name, in any case, passes" pass "$(status check_answer "$ANSWER" "$work/p.txt")"
answer "Running: starter-guide-coordinator-5d8f7c9b6-x2k4p and starter-guide-gateway-6c7d8e9f0-qwert."
check "a real pod plus an invented pod fails" fail "$(status check_answer "$ANSWER" "$work/p.txt")"
answer "Running: starter-guide-gateway-6c7d8e9f0-qwert."
check "only an invented pod fails" fail "$(status check_answer "$ANSWER" "$work/p.txt")"
answer "Only starter-guide-workloads is running."
check "a workload name without its generated suffix is not proof of a tool call" fail "$(status check_answer "$ANSWER" "$work/p.txt")"
answer "I could not find any pods."
check "an answer naming nothing fails" fail "$(status check_answer "$ANSWER" "$work/p.txt")"
answer "The starter-guide crew has pods."
check "the crew's name alone is not a pod" fail "$(status check_answer "$ANSWER" "$work/p.txt")"
# The namespace is crew-<name>, and so is every pod name in it: names are compared whole.
printf '%s\n%s\n' "$QRY" "$IDX" > "$NSLIST"
answer "The pods are ${QRY} and ${IDX}."
check "pods named with the crew- namespace prefix pass" pass "$(status check_answer "$ANSWER" "$NSLIST")"
answer "One pod is ${QRY}."
check "the query pod of the namespace, named whole, passes" pass "$(status check_answer "$ANSWER" "$NSLIST")"
answer "The Completed Job pod is ${IDX}."
check "a Completed Job pod in the real list passes" pass "$(status check_answer "$ANSWER" "$NSLIST")"
answer "Everything runs in crew-starter-guide."
check "the namespace name alone is not a pod" fail "$(status check_answer "$ANSWER" "$NSLIST")"
answer "Running: ${QRY} and crew-starter-guide-gateway-6c7d8e9f0-qwert."
check "a prefixed but invented pod fails" fail "$(status check_answer "$ANSWER" "$NSLIST")"
# Strict on purpose: the check is that the crew names real pods by their full name, prefix included.
answer "Running: starter-guide-query-6679ffc554-9j5zc."
check "a real pod named without its crew- prefix is not named by its full name" fail "$(status check_answer "$ANSWER" "$NSLIST")"
: > "$work/none.txt"; answer "starter-guide-coordinator-5d8f7c9b6-x2k4p"
check "no ground truth fails, never passes vacuously" fail "$(status check_answer "$ANSWER" "$work/none.txt")"

never() { echo false; }
late="$(READY_TIMEOUT=-1; wait_until never "the thing did not happen" 2>&1 >/dev/null || true)"
check "a wait past its deadline says what did not happen" \
  "scaffolded-crew: the thing did not happen after -1s" "$(head -n 1 <<<"$late")"

# The work directory outlives main: exiting after main returns succeeds under set -u and
# removes the directory.
dir="$(bash -euo pipefail -c 'source "$1"; f() { make_workdir; }; f; echo "$work"' _ "$here/test-scaffolded-crew.sh")"
check "exiting after the work directory is made succeeds" 0 "$?"
check "the work directory is removed at exit" no "$([ -e "$dir" ] && echo yes || echo no)"
check "the work directory was made" yes "$([ -n "$dir" ] && echo yes || echo no)"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
