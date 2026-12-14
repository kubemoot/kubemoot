#!/usr/bin/env bash
#
# Tier 3 dogfood e2e: drive Kubemoot THROUGH kmoot against a LIVE cluster - the
# real drift catch (if kmoot drifts from the operator's CRDs/endpoints, this fails).
#
# Two parts, by design:
#   A. Lifecycle on a SCAFFOLDED crew: status -> create -> apply -> Ready -> delete.
#      Proves scaffolding + CRD apply/cleanup. Self-cleaning.
#   B. Inference on an EXISTING known-good crew (default homelab-pilot): conversation
#      ask + fitness read/poll/download. Proves kmoot's conversation/fitness plumbing
#      against a crew that actually runs - decoupled from scaffold quality. Read-only +
#      ephemeral; it does NOT modify or delete the existing crew.
#
# DELIBERATELY NOT in per-push CI: needs a live cluster + operator. Run by hand or via
# the workflow_dispatch action.  Idempotent: unique scaffold namespace per run, a
# pre-run sweep of orphaned scaffold namespaces, and cleanup on EVERY exit (pass or fail).
#
# Requires: kmoot, kubectl (cluster-admin context).
#
set -euo pipefail

SCAFFOLD_NAME="dogfood"
SCAFFOLD_NS="kmctl-dogfood-$$-$(date +%s)"
WORKDIR="$(mktemp -d)"
# The two waits below measure the crew and its models. Both are reference values in seconds;
# the cluster's time scale (KubemootConfig spec.timeScale) multiplies them.
READY_TIMEOUT="${READY_TIMEOUT:-600}"
ASK_TIMEOUT="${ASK_TIMEOUT:-300}"
E2E_CREW="${E2E_CREW:-homelab-pilot}"
E2E_CREW_NS="${E2E_CREW_NS:-crew-homelab-pilot}"

need() { command -v "$1" >/dev/null 2>&1 || { echo "dogfood: missing tool: $1" >&2; exit 1; }; }
need kmoot; need kubectl
# shellcheck source=k8s/tests/lib-timescale.sh
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/../../k8s/tests/lib-timescale.sh"
TIME_SCALE_REQUIRED=true
resolve_time_scale
# A reference may be given as seconds (300), with a unit (300s, 5m, 1h); anything else is refused.
for var in READY_TIMEOUT ASK_TIMEOUT; do
  secs="$(duration_seconds "${!var}")" || { echo "dogfood: $var '${!var}' must be seconds or a number with s, m or h, such as 300, 300s or 5m" >&2; exit 1; }
  printf -v "$var" '%s' "$secs"
done
scale_wait "$READY_TIMEOUT" READY_TIMEOUT
scale_wait "$ASK_TIMEOUT" ASK_TIMEOUT

cleanup() {
  echo "== cleanup (runs on success or failure) =="
  kubectl kmoot delete crewfitnesssuite "$SCAFFOLD_NAME-starter" -n "$SCAFFOLD_NS" 2>/dev/null || true
  kubectl kmoot delete crew "$SCAFFOLD_NAME" -n "$SCAFFOLD_NS" 2>/dev/null || true
  kubectl delete namespace "$SCAFFOLD_NS" --ignore-not-found --wait=false 2>/dev/null || true
  rm -rf "$WORKDIR"
}
trap cleanup EXIT

echo "== idempotency: sweep orphaned scaffold namespaces from prior aborted runs =="
kubectl get ns -o name 2>/dev/null | grep '^namespace/kmctl-dogfood-' | grep -v "$SCAFFOLD_NS" \
  | xargs -r -n1 kubectl delete --ignore-not-found --wait=false 2>/dev/null || true

echo "== preflight: cluster reachable + Kubemoot installed =="
kubectl kmoot status

# ---- Part A: scaffold lifecycle ---------------------------------------------
echo "== A1 scaffold a crew (kubectl kmoot crew init) =="
kubectl kmoot crew init "$SCAFFOLD_NAME" --archetype kubernetes-reader --members 2 --no-input --dir "$WORKDIR"

echo "== A2 namespace + apply (kubectl kmoot apply, CRD-only) =="
kubectl create namespace "$SCAFFOLD_NS"
kubectl kmoot apply -f "$WORKDIR/$SCAFFOLD_NAME" -n "$SCAFFOLD_NS"

echo "== A3 wait for the crew to come Ready (<= ${READY_TIMEOUT}s) =="
deadline=$(( $(date +%s) + READY_TIMEOUT ))
until [ "$(kubectl get crew "$SCAFFOLD_NAME" -n "$SCAFFOLD_NS" -o jsonpath='{.status.ready}' 2>/dev/null)" = "true" ]; do
  [ "$(date +%s)" -gt "$deadline" ] && { echo "dogfood: scaffold crew not Ready in time" >&2; exit 1; }
  sleep 5
done
echo "scaffold crew Ready; deleting it (lifecycle proven)"
kubectl kmoot delete crew "$SCAFFOLD_NAME" -n "$SCAFFOLD_NS"

# ---- Part B: inference against an existing crew ------------------------------
echo "== B1 confirm the existing crew $E2E_CREW is Ready and has a model (phase Ready, not WaitingForCapacity) =="
[ "$(kubectl get crew "$E2E_CREW" -n "$E2E_CREW_NS" -o jsonpath='{.status.phase}' 2>/dev/null)" = "Ready" ] \
  || { echo "dogfood: existing crew $E2E_CREW (-n $E2E_CREW_NS) not Ready; set E2E_CREW/E2E_CREW_NS" >&2; exit 1; }

echo "== B2 ask it a question (kubectl kmoot conversation ask) =="
kubectl kmoot conversation ask "$E2E_CREW" "Briefly, what is this crew responsible for?" --quiet -n "$E2E_CREW_NS" --timeout "${ASK_TIMEOUT}s"

echo "== B3 fitness read plumbing on an existing suite =="
SUITE="$(kubectl get crewfitnesssuites -n "$E2E_CREW_NS" -o jsonpath='{.items[0].metadata.name}' 2>/dev/null)"
if [ -n "$SUITE" ]; then
  echo "  suite: $SUITE"
  # capture before head: piping kmoot into head closes the pipe early -> SIGPIPE -> pipefail.
  scn="$(kubectl kmoot fitness scenarios "$SUITE" -n "$E2E_CREW_NS")"
  printf '%s\n' "$scn" | head -3
  kubectl kmoot fitness get "$SUITE" -n "$E2E_CREW_NS"
  kubectl kmoot fitness run "$SUITE" -n "$E2E_CREW_NS" --timeout 2m   # already Completed -> returns at once (tests poll path)
  kubectl kmoot fitness download "$SUITE" -n "$E2E_CREW_NS" --output-file "$WORKDIR/$SUITE.xlsx"
  [ -s "$WORKDIR/$SUITE.xlsx" ] || { echo "dogfood: artifact download empty" >&2; exit 1; }
  echo "  artifact: $(wc -c < "$WORKDIR/$SUITE.xlsx") bytes"
else
  echo "  no existing suite in $E2E_CREW_NS; skipping fitness read steps"
fi

echo "== PASS: kmoot drove scaffold lifecycle + live inference against $E2E_CREW =="
