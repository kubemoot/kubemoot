#!/usr/bin/env bash
# The first crew you make works: scaffold the crew `kubectl kmoot crew init` writes, install it on the
# quickstart cluster, wait for it by state, ask it about its own namespace, and check the
# answer against the cluster.
#
# Run it after `kubectl kmoot install`, on the same cluster (it needs the operator and the catalog
# model the quickstart installs; the scaffold ships no Models). quickstart.yaml runs it
# against a release candidate, with a kmoot candidate built by kmoot-ref.sh.
#
# The check proves the crew answers from real tool output and invents nothing, which is
# what a release gate is for (how completely a model lists things is the fitness suite's
# job). The ground truth is `kubectl get pods` for the crew's namespace. The answer passes
# when it names at least one real pod by its full generated name (a name no model can
# guess without calling its tool) and names no pod that does not exist. One ask, no retry;
# a miss fails with the answer and what was expected.
#
# Requires: kubectl (pointed at the cluster), kmoot (KMOOT_BIN, default: on PATH).
#
# Environment (all optional):
#   KMOOT_BIN           the kmoot binary (default: kubectl-kmoot)
#   CREW            name of the scaffolded crew (default: starter-guide)
#   MEMBERS         specialists beside the coordinator (default: 1, the scaffold's default)
#   QUESTION        what to ask (default: names every pod in the crew's namespace)
#   READY_TIMEOUT   safety net in seconds for the crew to become ready (default 900)
#   ASK_TIMEOUT     safety net for the discussion (default 15m)
#
# The waits poll Kubernetes status; the timeouts only stop a run that will never finish.
set -euo pipefail

KMOOT_BIN="${KMOOT_BIN:-kubectl-kmoot}"
CREW="${CREW:-starter-guide}"
MEMBERS="${MEMBERS:-1}"
NS="crew-${CREW}"
QUESTION="${QUESTION:-Which pods are running in your namespace? Name every one of them.}"
READY_TIMEOUT="${READY_TIMEOUT:-900}"
ASK_TIMEOUT="${ASK_TIMEOUT:-15m}"

need() { command -v "$1" >/dev/null 2>&1 || { echo "scaffolded-crew: missing tool: $1" >&2; exit 2; }; }
step() { printf '\n== %s ==\n' "$*"; }

# crew_state: "true" when the crew is reconciled and a model in the catalog can run it.
# The phase alone is not enough on the way to Ready, and Ready alone is also true while
# the crew waits for capacity.
crew_state() {
  local phase capacity
  phase="$(kubectl get crew "$CREW" -n "$NS" -o jsonpath='{.status.phase}')"
  capacity="$(kubectl get crew "$CREW" -n "$NS" -o jsonpath='{.status.conditions[?(@.type=="CapacityAvailable")].status}')"
  [ "$phase" = "Ready" ] && [ "$capacity" = "True" ] && echo true || echo false
}

# diagnose: what the crew says about itself and what its agents report, for a failed run.
diagnose() {
  echo "--- crew $CREW ---" >&2
  kubectl get crew "$CREW" -n "$NS" -o jsonpath='phase={.status.phase}{"\n"}{range .status.conditions[*]}{.type}={.status} ({.reason}) {.message}{"\n"}{end}' >&2 || true
  echo "--- agents ---" >&2
  kubectl get agents -n "$NS" -o custom-columns='AGENT:.metadata.name,PHASE:.status.phase,MESSAGE:.status.message' >&2 || true
  echo "--- pods ---" >&2
  kubectl get pods -n "$NS" -o wide >&2 || true
  echo "--- warning events ---" >&2
  kubectl get events -n "$NS" --field-selector type=Warning --sort-by=.lastTimestamp >&2 || true
  # The uninstall that follows removes the namespace, so the agents' own words are printed here.
  echo "--- agent logs ---" >&2
  kubectl logs -n "$NS" -l "kubemoot.ai/crew=$CREW" --all-containers --prefix --tail=80 >&2 || true
}

# gateway_state: "true" when the crew's tools can be asked for: every tool server of the namespace has
# its tools recorded, and every gateway is Ready with each of them, by name, among its registered
# servers (a count would also be met by core servers from the operator's namespace). A gateway is
# Ready only once it holds the callers list the operator last wrote, so an agent's first tool list is
# not refused or empty.
gateway_state() {
  local servers gateways
  servers="$(kubectl get mcpservers -n "$NS" -o jsonpath='{range .items[*]}{.metadata.name}={.status.tools[0].name}{"\n"}{end}')"
  gateways="$(kubectl get mcpgateways -n "$NS" -o jsonpath='{range .items[*]}{.status.ready}:{range .status.mcpServers[*]}{@}{","}{end}{"\n"}{end}')"
  if [ -z "$servers" ] || [ -z "$gateways" ] || grep -q '=$' <<<"$servers"; then
    echo false; return
  fi
  awk -F: -v names="$(cut -d= -f1 <<<"$servers" | paste -sd,)" '
    BEGIN { count = split(names, want, ",") }
    $1 != "true" { bad = 1 }
    { for (i = 1; i <= count; i++) if (index("," $2, "," want[i] ",") == 0) bad = 1 }
    END { print bad ? "false" : "true" }' <<<"$gateways"
}

# wait_until STATE WHAT: poll the state function until it prints "true"; WHAT names it for a failure.
wait_until() {
  local state="$1" what="$2" deadline=$(( $(date +%s) + READY_TIMEOUT ))
  until [ "$("$state" 2>/dev/null)" = "true" ]; do
    if [ "$(date +%s)" -gt "$deadline" ]; then
      echo "scaffolded-crew: $what after ${READY_TIMEOUT}s" >&2
      diagnose; return 1
    fi
    sleep 5
  done
}

wait_for_crew() {
  wait_until crew_state "crew $CREW not Ready with capacity" || return 1
  echo "crew $CREW is Ready and has capacity"
}

# wait_for_rollouts: succeed when every deployment of the namespace has finished rolling out.
wait_for_rollouts() {
  local d
  for d in $(kubectl get deployments -n "$NS" -o name); do
    kubectl rollout status "$d" -n "$NS" --timeout="${READY_TIMEOUT}s" || return 1
  done
}

# pods: the full name of each pod in the namespace, one per line, sorted. A pod of a Completed Job
# is real, so the crew may name it and is not inventing it.
pods() {
  kubectl get pods -n "$NS" -o name | sed 's#^pod/##' | sort -u
}

# pod_tokens: the whole names in the lowercased text on stdin that could be a pod of this crew: they
# contain "<crew>-" and end in a five-character generated segment. A name is compared whole, so a
# namespace prefix (crew-<name>-...) is part of the name and never cut off.
pod_tokens() {
  tr '[:upper:]' '[:lower:]' | grep -oE '[a-z0-9][a-z0-9-]+' | grep -F -- "${CREW}-" | grep -E -- '-[a-z0-9]{5}$' | sort -u || true
}

# check_answer ANSWER_FILE PODS_FILE: succeed when the answer names at least one real pod by
# its full generated name and names no pod of this crew that does not exist. A pod-shaped
# name is the crew's name followed by name parts and a generated suffix.
check_answer() {
  local answer="$1" real="$2" claimed invented named
  claimed="$(pod_tokens < "$answer")"
  named="$(printf '%s\n' "$claimed" | grep -xF -f "$real" || true)"
  invented="$(printf '%s\n' "$claimed" | grep -vxF -f "$real" | grep -E -- '-[a-z0-9]{6,10}-[a-z0-9]{5}$' || true)"
  echo "named $(printf '%s' "$named" | grep -c . || true) real pod(s) by full name; invented $(printf '%s' "$invented" | grep -c . || true)"
  [ -n "$named" ] && printf '%s\n' "$named" | sed 's/^/  real     /'
  [ -n "$invented" ] && printf '%s\n' "$invented" | sed 's/^/  invented /'
  [ -n "$named" ] && [ -z "$invented" ]
}

# make_workdir sets the script-wide work directory and removes it when the script exits.
# It is not local to main: the EXIT trap runs after main returns, under set -u.
work=""
make_workdir() {
  work="$(mktemp -d)"
  trap 'rm -rf "$work"' EXIT
}

main() {
  need kubectl; need "$KMOOT_BIN"
  local answer_file
  make_workdir

  step "1/4 Scaffold the crew with $("$KMOOT_BIN" version 2>&1 | head -n 1)"
  # The Kubernetes-reading starter, named for its Moot so the namespace is $NS. Init writes the
  # crew's directory, its access/ directory and $CREW-moot.yaml beside it, and changes no cluster.
  "$KMOOT_BIN" crew init "$CREW" --template=kubernetes-reader --members "$MEMBERS" --moot "$NS" --no-input --dir "$work"

  step "2/4 Install it in namespace $NS, which its Moot makes"
  # The steps are the ones init prints and the docs give: create the Moot only when it does not
  # exist, wait for the namespace it makes, apply access/, then kubectl kmoot apply the crew. The Moot init
  # wrote lets anonymous callers ask, which this local, single-user kind cluster needs (its kubeconfig
  # signs in with a client certificate, so kmoot has no bearer token to present).
  kubectl get moot "$NS" >/dev/null 2>&1 || kubectl create -f "$work/$CREW-moot.yaml"
  if ! kubectl wait --for=jsonpath="{.status.namespace}=$NS" "moot/$NS" --timeout="${READY_TIMEOUT}s"; then
    echo "scaffolded-crew: the Moot did not take namespace $NS" >&2
    kubectl get moot "$NS" -o yaml >&2 || true
    diagnose; exit 1
  fi
  kubectl apply -f "$work/$CREW/access"
  "$KMOOT_BIN" apply -f "$work/$CREW"

  step "3/4 Wait for the crew, by state (phase Ready and CapacityAvailable True)"
  wait_for_crew
  # The crew's own workloads (agents, tool server, gateway, discussion gateway) are what the
  # question is about; wait until each deployment is available so the pods exist to be named.
  if ! kubectl wait --for=condition=Available deployment --all -n "$NS" --timeout="${READY_TIMEOUT}s"; then
    echo "scaffolded-crew: the crew's deployments did not become available" >&2
    diagnose; exit 1
  fi
  # Available is also true while an old ReplicaSet still serves: a pod the operator replaces once its
  # bus credential exists is still Terminating, and a port-forward to it closes mid-question. Wait for
  # each rollout to finish (every replica updated, the old ones gone), so the question meets the pods that stay.
  if ! wait_for_rollouts; then
    echo "scaffolded-crew: a deployment's rollout did not finish" >&2
    diagnose; exit 1
  fi
  # A running gateway is not yet a serving one: the crew's Ready phase does not wait on it.
  wait_until gateway_state "the crew's tool gateway is not serving its tools"

  step "4/4 Ask: $QUESTION"
  answer_file="$work/answer.txt"
  if ! "$KMOOT_BIN" conversation ask "$CREW" "$QUESTION" --quiet -n "$NS" --timeout "$ASK_TIMEOUT" > "$answer_file"; then
    echo "scaffolded-crew: kubectl kmoot conversation ask failed" >&2
    # An answer that is a failure is printed too: it says what the agents could not do.
    cat "$answer_file" >&2
    diagnose; exit 1
  fi
  printf '\n--- answer ---\n%s\n--------------\n' "$(cat "$answer_file")"
  [ -s "$answer_file" ] || { echo "scaffolded-crew: the crew gave no answer" >&2; diagnose; exit 1; }

  # The ground truth is read after the answer, from the live cluster.
  pods > "$work/pods.txt"
  echo "the namespace runs: $(paste -sd' ' "$work/pods.txt")"
  if ! check_answer "$answer_file" "$work/pods.txt"; then
    echo "scaffolded-crew: the answer does not show real tool output (no real pod named, or a pod invented)" >&2
    diagnose; exit 1
  fi
  echo "scaffolded-crew: PASS"
}

# Sourced (by the tests), it defines the functions and runs nothing.
if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
