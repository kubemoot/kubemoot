#!/usr/bin/env bash
# The bus isolation test, on kind.
#
# It builds the operator from this checkout, makes the trust with bus-init, installs NATS in operator
# mode with the full resolver and the operator, and creates two namespaces: team-a with crews alpha
# and bravo, and team-b with a crew that is also called alpha, each crew with one agent. The operator
# signs an account per namespace and a credential per component. A break-glass credential for each
# namespace seeds data; the matrix in operator/pkg/natsaccounts/live_test.go then runs with the
# credentials the operator made and asserts that crew alpha of team-a does its own work, and that every
# read, list, watch, consumer creation, object get, write and forged delivery against crew bravo and
# against crew alpha of team-b is refused or finds nothing. It checks the break-glass credential reads
# and changes nothing, that no anonymous connection is accepted, and that every component credential
# expires.
#
# The crews have no models and no running agents: everything is decided by the credentials and the
# server. Nothing real is called and the run needs no accelerator.
#
# Usage: two-crews.sh
# Environment:
#   KEEP_CLUSTER=1   leave the kind cluster after the run
#   ISOLATION_KIND_CLUSTER=name   use this existing kind cluster (and the kubeconfig in KUBECONFIG)
#                    instead of making and deleting one
# The kubeconfig is a throwaway file: the default kubeconfig is never read or changed.
# Needs: kind (or a cluster), kubectl, helm, docker, go, python3.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
CLUSTER="${ISOLATION_KIND_CLUSTER:-kubemoot-isolation-$$}"
OWN_CLUSTER=true
[ -z "${ISOLATION_KIND_CLUSTER:-}" ] || OWN_CLUSTER=false
IMAGE_TAG=ci

need() { command -v "$1" >/dev/null 2>&1 || { echo "isolation: missing tool: $1" >&2; exit 2; }; }
for t in kubectl helm docker go python3; do need "$t"; done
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

step() { printf '\n== %s ==\n' "$*"; }

# wait_until LABEL SECONDS COMMAND...: poll until COMMAND succeeds. The budget is a safety net.
wait_until() {
  local label="$1" budget="$2"; shift 2
  local deadline=$(( $(date +%s) + budget ))
  until "$@" >/dev/null 2>&1; do
    [ "$(date +%s)" -lt "$deadline" ] || { echo "isolation: $label not ready after ${budget}s" >&2; return 1; }
    sleep 3
  done
}

step "cluster"
if $OWN_CLUSTER; then
  need kind
  export KUBECONFIG="$work/kubeconfig"
  kind create cluster --name "$CLUSTER" --kubeconfig "$KUBECONFIG" --wait 180s >/dev/null
fi
kubectl get nodes -o name

step "the operator image, built from this checkout"
mkdir -p "$work/image"
cp /etc/ssl/certs/ca-certificates.crt "$work/image/ca-certificates.crt"
printf 'FROM scratch\nCOPY ca-certificates.crt /etc/ssl/certs/ca-certificates.crt\nCOPY app /app\nUSER 65532:65532\nENTRYPOINT ["/app"]\n' >"$work/image/Dockerfile"
(cd "$ROOT/operator" && "$ROOT/.github/scripts/go-build-static.sh" "$work/image/app" ./cmd/)
docker build -q -t "ghcr.io/kubemoot/kubemoot-operator:$IMAGE_TAG" "$work/image" >/dev/null
kind load docker-image --name "$CLUSTER" "ghcr.io/kubemoot/kubemoot-operator:$IMAGE_TAG" >/dev/null

step "the trust (bus-init) and NATS in operator mode"
kubectl create namespace kubemoot --dry-run=client -o yaml | kubectl apply -f - >/dev/null
"$work/image/app" bus-init --namespace kubemoot >"$work/bus-init.out"
python3 - "$work/bus-init.out" "$work/trust-secret.yaml" "$work/trust-values.yaml" <<'PY'
import sys
secret, _, values = open(sys.argv[1]).read().partition("# ---- nats-values ----")
open(sys.argv[2], "w").write(secret)
open(sys.argv[3], "w").write(values)
PY
kubectl apply -f "$work/trust-secret.yaml" >/dev/null
nats_chart="$("$ROOT/quickstart/fetch-chart.sh" nats https://nats-io.github.io/k8s/helm/charts/ nats "$work/nats-chart")"
helm upgrade --install nats "$nats_chart" --namespace nats --create-namespace \
  --values "$ROOT/quickstart/nats-values.yaml" --values "$work/trust-values.yaml" --wait --timeout 10m >/dev/null

step "the operator"
chart="$ROOT/operator/chart/kubemoot-operator"
helm dependency build "$chart" >/dev/null
kubectl apply --server-side --force-conflicts -f "$chart/crds" >/dev/null
helm upgrade --install kubemoot-operator "$chart" --namespace kubemoot \
  --values "$ROOT/test/identity/operator-values.yaml" \
  --set "nats.bus.defaultStorageCap=2GiB" \
  --set "image.tag=$IMAGE_TAG" --set "image.pullPolicy=IfNotPresent" >/dev/null
# Not helm --wait: it would also wait for the placement service, whose image this test does not
# load and whose NATS credentials the operator makes only once a crew exists. The test needs the operator.
kubectl -n kubemoot rollout status deploy/kubemoot-operator --timeout=300s

step "two namespaces, three crews, one agent each"
for spec in team-a:alpha:scout team-a:bravo:ranger team-b:alpha:scout; do
  IFS=: read -r ns crew agent <<<"$spec"
  kubectl create namespace "$ns" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  kubectl apply -f - >/dev/null <<YAML
apiVersion: kubemoot.ai/v1alpha1
kind: Crew
metadata: {name: $crew, namespace: $ns}
spec:
  description: "Isolation test crew"
  discussion: {enabled: true}
---
apiVersion: kubemoot.ai/v1alpha1
kind: Agent
metadata:
  name: $agent
  namespace: $ns
  labels: {kubemoot.ai/crew: $crew}
spec:
  capabilities: [reasoning]
  discussRole: coordinator
YAML
done
secret_ready() { kubectl -n "$1" get secret "$2" -o name; }
for spec in team-a:nats.a.alpha.scout.agent team-a:nats.a.alpha.scout.sidecar team-a:nats.d.door team-a:nats.a.bravo.ranger.agent \
            team-b:nats.a.alpha.scout.agent team-b:nats.d.door; do
  wait_until "credential Secret ${spec#*:} in ${spec%%:*}" 300 secret_ready "${spec%%:*}" "${spec#*:}"
done

step "the credentials every component got expire"
for spec in team-a:nats.a.alpha.scout.agent team-b:nats.d.door; do
  exp="$(kubectl -n "${spec%%:*}" get secret "${spec#*:}" -o jsonpath='{.metadata.annotations.kubemoot\.ai/nats-expires}')"
  [ -n "$exp" ] && [ "$exp" -gt "$(date +%s)" ] && [ "$exp" -le "$(( $(date +%s) + 31 * 24 * 3600 ))" ] \
    || { echo "FAIL ${spec#*:} has no expiry within 30 days: '$exp'" >&2; exit 1; }
  echo "ok   ${spec#*:} expires at $exp"
done

step "break-glass credentials (a write one per namespace to seed data, a read-only one)"
for spec in bga:team-a:true bgb:team-b:true bgr:team-a:false; do
  IFS=: read -r name ns write <<<"$spec"
  kubectl apply -f - >/dev/null <<YAML
apiVersion: kubemoot.ai/v1alpha1
kind: BusAccess
metadata: {name: $name}
spec: {namespace: $ns, reason: "isolation test seeds and inspects the namespace", duration: 30m, write: $write}
YAML
  wait_until "BusAccess $name" 120 test "$(kubectl get busaccess "$name" -o jsonpath='{.status.phase}')" = Active
done

step "the credentials, and the server"
creds="$work/creds"; mkdir -p "$creds"
export_creds() { # NAMESPACE SECRET FILENAME-NAMESPACE FILENAME-NAME [SECRET-NAMESPACE]
  kubectl -n "${5:-$1}" get secret "$2" -o jsonpath='{.data.nats\.creds}' | base64 -d >"$creds/$3__$4.creds"
}
for spec in team-a:nats.a.alpha.scout.agent team-a:nats.a.alpha.scout.sidecar team-a:nats.d.door team-a:nats.a.bravo.ranger.agent; do
  export_creds "${spec%%:*}" "${spec#*:}" "${spec%%:*}" "${spec#*:}"
done
export_creds team-b nats.a.alpha.scout.agent team-b nats.a.alpha.scout.agent
export_creds team-b nats.d.door team-b nats.d.door
export_creds kubemoot busaccess-bga team-a breakglass kubemoot
export_creds kubemoot busaccess-bgb team-b breakglass kubemoot
export_creds kubemoot busaccess-bgr team-a breakglass-read kubemoot
kubectl -n nats port-forward svc/nats 14222:4222 >/dev/null 2>&1 &
forward_pid=$!
wait_until "the port-forward to NATS" 60 bash -c 'exec 3<>/dev/tcp/127.0.0.1/14222'

step "the isolation matrix"
(cd "$ROOT/operator" && ISOLATION_NATS_URL=nats://127.0.0.1:14222 ISOLATION_CREDS_DIR="$creds" \
  go test ./pkg/natsaccounts/ -run 'TestLive' -count=1 -v)

step "the break-glass credential is revoked when its access is deleted"
before="$(kubectl -n kubemoot get secret busaccess-bgr -o name)"
kubectl delete busaccess bgr >/dev/null
wait_until "the break-glass Secret to go" 60 bash -c '! kubectl -n kubemoot get secret busaccess-bgr >/dev/null 2>&1'
echo "ok   $before was removed with its access"
echo "PASS: bus isolation"
