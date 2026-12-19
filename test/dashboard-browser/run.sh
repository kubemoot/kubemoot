#!/usr/bin/env bash
# The dashboard browser test, on kind.
#
# It builds the operator and the dashboard from this checkout, installs them on kind with NATS, applies
# a Moot with two crews whose agents have prompt modules, signs a ServiceAccount in the way
# dashboards.sh does (a short-lived token) and drives the dashboard in Chromium with Playwright
# (dashboard/e2e/*.spec.ts). The dashboard's component tests run in jsdom and miss what only a real
# browser computes: an overlay that covers a card, a page that folds on its live refresh.
#
# The crews have no model and the agents answer nothing: every assertion is about what the dashboard
# shows of the objects the operator made. Nothing real is called and the run needs no accelerator.
#
# Usage: run.sh [PLAYWRIGHT ARGS...]    for example: run.sh -g "filters"
# Environment:
#   KEEP_CLUSTER=1   leave the kind cluster and the port-forward's kubeconfig after the run
#   BROWSER_KIND_CLUSTER=name   use this existing kind cluster (and the kubeconfig in KUBECONFIG)
#                    instead of making and deleting one
#   DASHBOARD_PORT   the local port of the dashboard (38080)
# The kubeconfig is a throwaway file: the default kubeconfig is never read or changed.
# Needs: kind (or a cluster), kubectl, helm, docker, go, python3, yq, npm (the Node of dashboard/.nvmrc).
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
# shellcheck source=../lib-nats.sh
source "$HERE/../lib-nats.sh"
# shellcheck source=../lib-kind.sh
source "$HERE/../lib-kind.sh"
export KIND_TEST=dashboard-browser

CLUSTER="${BROWSER_KIND_CLUSTER:-kubemoot-browser-$$}"
OWN_CLUSTER=true
[ -z "${BROWSER_KIND_CLUSTER:-}" ] || OWN_CLUSTER=false
export IMAGE_TAG=ci
PORT="${DASHBOARD_PORT:-38080}"
URL="http://localhost:$PORT"
# The Node run image the dashboard is packaged on, by digest. The version equals dashboard/.nvmrc.
NODE_IMAGE="node:24-bookworm-slim@sha256:115c0283a4266dd3efe6c0cd3841738842d8fd66fb8b4fd2eebbaee2ff7d27b8"
FIXTURE_NAMESPACE=browser

for t in kubectl helm docker go python3 yq npm; do
  command -v "$t" >/dev/null 2>&1 || { echo "dashboard-browser: missing tool: $t" >&2; exit 2; }
done
work="$(mktemp -d)"
forward_pid=""

cleanup() {
  local rc=$?
  [ -z "$forward_pid" ] || kill "$forward_pid" 2>/dev/null || true
  if $OWN_CLUSTER; then
    if [ -n "${KEEP_CLUSTER:-}" ]; then
      echo "cluster kept: KUBECONFIG=$work/kubeconfig (kind delete cluster --name $CLUSTER)"
      exit "$rc"
    fi
    kind delete cluster --name "$CLUSTER" >/dev/null 2>&1 || true
  fi
  rm -rf "$work"
  exit "$rc"
}
trap cleanup EXIT

# The state each wait reads. The commands run on every poll.
moot_namespace_exists() { kubectl get namespace "$FIXTURE_NAMESPACE" -o name; }
policy_ready() { [ -n "$(kubectl -n "$FIXTURE_NAMESPACE" get configmap "$1-policy" -o jsonpath='{.data.system\.txt}')" ]; }
agent_deployed() { kubectl -n "$FIXTURE_NAMESPACE" get deployment "$1" -o name; }
dashboard_answers() { curl -fsS "$URL/dashboard/api/health"; }

# build_dashboard_image: the dashboard server built from this checkout, packaged on the Node run
# image, loaded into kind. The runtime needs the built server and its production dependencies.
build_dashboard_image() {
  (cd "$ROOT/dashboard" && npm ci --no-audit --no-fund >/dev/null && npm run build >/dev/null)
  local ctx="$work/dashboard-image"
  mkdir -p "$ctx"
  cp -R "$ROOT/dashboard/build" "$ROOT/dashboard/server.js" "$ROOT/dashboard/package.json" "$ROOT/dashboard/package-lock.json" "$ctx/"
  (cd "$ctx" && npm ci --omit=dev --ignore-scripts --no-audit --no-fund >/dev/null)
  # The chart runs the container as user 1002, group 1001 (the Paketo run image's cnb user).
  printf 'FROM %s\nWORKDIR /workspace\nCOPY --chown=1002:1001 . /workspace\nUSER 1002:1001\nENTRYPOINT ["node", "server.js"]\n' "$NODE_IMAGE" >"$ctx/Dockerfile"
  docker build -q -t "ghcr.io/kubemoot/dashboard:$IMAGE_TAG" "$ctx" >/dev/null
  kind load docker-image --name "$CLUSTER" "ghcr.io/kubemoot/dashboard:$IMAGE_TAG" >/dev/null
}

# apply_fixtures: the Moot first (it makes the namespace), then what lives in the namespace.
apply_fixtures() {
  kubectl apply -f "$HERE/fixtures/moot.yaml" >/dev/null
  wait_until "the Moot's namespace" 120 moot_namespace_exists
  kubectl apply -f "$HERE/fixtures/promptmodules.yaml" -f "$HERE/fixtures/crews.yaml" -f "$HERE/fixtures/agents.yaml" -f "$HERE/fixtures/declarations.yaml" >/dev/null
  kubectl apply -f "$HERE/fixtures/user-rbac.yaml" >/dev/null
}

# retired_hook_manifest: the retired-CRDs template of a server-side dry run of the chart. A dry run pulls no image;
# the template's lookup reads the CRDs of the cluster. Empty when the template renders nothing.
retired_hook_manifest() {
  helm upgrade --install kubemoot-operator "$ROOT/operator/chart/kubemoot-operator" --namespace kubemoot \
    --dry-run=server --values "$ROOT/test/identity/operator-values.yaml" --values "$HERE/operator-values.yaml" \
    --set "dashboard.auth.origin=$URL" |
    awk '/^# Source: .*retired-crds.yaml/ {on=1; next} /^# Source:/ {on=0} on'
}

retired_fail() { echo "dashboard-browser: $1" >&2; return 1; }

# check_retired_crds_lookup: a cluster without the retired CRD renders no hook; with it, the chart renders the Job and a
# ClusterRole whose resourceNames are exactly that CRD.
check_retired_crds_lookup() {
  local retired=rerankmodels.kubemoot.ai manifest
  kubectl apply --server-side --force-conflicts -f "$ROOT/operator/chart/kubemoot-operator/crds" >/dev/null
  manifest="$(retired_hook_manifest)"
  [ -z "$manifest" ] || retired_fail "a cluster without $retired renders the retired-CRDs hook"
  kubectl apply -f - >/dev/null <<YAML
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: $retired}
spec:
  group: kubemoot.ai
  names: {kind: RerankModel, plural: rerankmodels, singular: rerankmodel}
  scope: Namespaced
  versions:
  - {name: v1alpha1, served: true, storage: true, schema: {openAPIV3Schema: {type: object, x-kubernetes-preserve-unknown-fields: true}}}
YAML
  manifest="$(retired_hook_manifest)" || { kubectl delete crd "$retired" >/dev/null; return 1; }
  kubectl delete crd "$retired" >/dev/null
  grep -q '^kind: Job$' <<<"$manifest" || retired_fail "with $retired present the chart renders no retired-CRDs Job"
  [ "$(yq -N 'select(.kind == "ClusterRole") | .rules[0].resourceNames | join(",")' <<<"$manifest")" = "$retired" ] \
    || retired_fail "the retired-CRDs ClusterRole does not name exactly $retired"
}

step "cluster"
if $OWN_CLUSTER; then
  command -v kind >/dev/null 2>&1 || { echo "dashboard-browser: missing tool: kind" >&2; exit 2; }
  export KUBECONFIG="$work/kubeconfig"
  kind create cluster --name "$CLUSTER" --kubeconfig "$KUBECONFIG" --wait 180s >/dev/null
fi
kubectl get nodes -o name

step "images built from this checkout"
build_go_image kubemoot-operator operator ./cmd/
build_dashboard_image

step "NATS and the operator, with the dashboard"
install_nats_operator_mode "$ROOT" "$work/image/app" "$work"
# The dashboard's origin must equal the address the browser uses, or its sign-in is refused as a
# cross-site request.
install_operator "$ROOT/test/identity/operator-values.yaml" \
  --values "$HERE/operator-values.yaml" --set "dashboard.auth.origin=$URL"

step "the retired-CRDs hook renders only when a listed CRD exists"
check_retired_crds_lookup

step "the Moot, its crews and agents"
apply_fixtures
for agent in alpha-coordinator alpha-guide bravo-coordinator; do
  wait_until "the policy of $agent" 300 policy_ready "$agent"
  wait_until "the Deployment of $agent" 120 agent_deployed "$agent"
done
kubectl -n kubemoot wait --for=condition=Available deployment -l app.kubernetes.io/name=dashboard --timeout=300s

step "the dashboard, and a token"
dashboard_service="$(kubectl -n kubemoot get svc -l app.kubernetes.io/name=dashboard -o jsonpath='{.items[0].metadata.name}')"
kubectl -n kubemoot port-forward "svc/$dashboard_service" "$PORT:80" >/dev/null 2>&1 &
forward_pid=$!
wait_until "the dashboard behind the port-forward" 120 dashboard_answers
DASHBOARD_TOKEN="$(kubectl create token kubemoot-dashboard-user -n kubemoot --duration=1h)"

step "Playwright"
cd "$ROOT/dashboard"
npx playwright install chromium >/dev/null
export DASHBOARD_URL="$URL" DASHBOARD_TOKEN FIXTURE_NAMESPACE
npm run test:browser -- "$@"
