#!/usr/bin/env bash
# Medium tier (not PR CI): proves on a real API server that the placement service's Role and its
# ValidatingAdmissionPolicy let its ServiceAccount set and remove the kubemoot.ai/placement-role=leader
# label on placement service Pods, list pods, and nothing else. A mistake in the policy's CEL would block
# the leader label and leave the placement Service with no endpoint, which a render test cannot show.
# Creates a throwaway kind cluster with a throwaway KUBECONFIG and deletes both on exit.
# Needs kind, docker, helm, yq, kubectl. KIND_NODE_IMAGE picks the node image (Kubernetes 1.30 or later).
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
image="${KIND_NODE_IMAGE:-kindest/node:v1.31.4}"
cluster="placement-vap-$$"
ns=kubemoot
name=kubemoot-operator-placement-service
role=kubemoot.ai/placement-role
workdir="$(mktemp -d)"
export KUBECONFIG="$workdir/kubeconfig"
failures=0

cleanup() { kind delete cluster --name "$cluster" >/dev/null 2>&1 || true; rm -rf "$workdir"; }
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; failures=$((failures + 1)); }
pass() { echo "ok:   $*"; }

helm dependency build "$chart" >/dev/null
kind create cluster --name "$cluster" --image "$image" --wait 120s >/dev/null
kubectl create namespace "$ns" >/dev/null

# Only the access objects, as the chart renders them, with the policy API declared.
helm template kubemoot-operator "$chart" --namespace "$ns" \
  --api-versions admissionregistration.k8s.io/v1/ValidatingAdmissionPolicy \
  --show-only templates/placement-service.yaml |
  yq 'select(.kind == "ServiceAccount" or .kind == "Role" or .kind == "RoleBinding" or .kind == "ValidatingAdmissionPolicy" or .kind == "ValidatingAdmissionPolicyBinding")' >"$workdir/access.yaml"
[ "$(yq -N '.kind' "$workdir/access.yaml" | grep -c .)" = 5 ] || { echo "FAIL: the chart did not render the five access objects" >&2; exit 1; }
kubectl apply -f "$workdir/access.yaml" >/dev/null
# The policy is evaluated once the API server has compiled its expressions: wait for a clean status.
for _ in $(seq 1 30); do
  [ -z "$(kubectl get validatingadmissionpolicy "$name-role-label" -o jsonpath='{.status.typeChecking.expressionWarnings}')" ] && break
  sleep 1
done
sleep 3

pod() { # pod <name> <component-label-value>
  kubectl -n "$ns" apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: $1
  labels:
    app.kubernetes.io/component: $2
    keep: me
spec:
  containers:
    - name: c
      image: registry.k8s.io/pause:3.9
YAML
}
pod placement-a placement-service
pod other-b not-placement

as=(--as "system:serviceaccount:$ns:$name" -n "$ns")
# The same calls PodRoleLabeler makes through its client: a read of the Pod, then one PATCH request with a JSON
# merge patch body, authenticated as the ServiceAccount with a token it is issued.
server="$(kubectl config view --minify -o jsonpath='{.clusters[0].cluster.server}')"
kubectl config view --minify --raw -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' | base64 -d >"$workdir/ca.crt"
token="$(kubectl -n "$ns" create token "$name")"
patch() {
  local body code
  body="$workdir/response.json"
  curl -sSf -o /dev/null --cacert "$workdir/ca.crt" -H "Authorization: Bearer $token" "$server/api/v1/namespaces/$ns/pods/$1" ||
    { echo "the read before the patch was refused"; return 1; }
  code="$(curl -sS -o "$body" -w '%{http_code}' --cacert "$workdir/ca.crt" -X PATCH \
    -H "Authorization: Bearer $token" -H 'Content-Type: application/merge-patch+json' \
    --data "$2" "$server/api/v1/namespaces/$ns/pods/$1")"
  if [ "$code" = 200 ]; then return 0; fi
  yq -p json '.message' "$body" 2>/dev/null || cat "$body"
  return 1
}
label() { kubectl -n "$ns" get pod "$1" -o jsonpath="{.metadata.labels.${2//./\\.}}"; }

expect_allowed() { # expect_allowed <label> <pod> <patch>
  if out="$(patch "$2" "$3")"; then pass "$1"; else fail "$1: denied: $out"; fi
}
expect_denied() {
  if out="$(patch "$2" "$3")"; then fail "$1: allowed"; else pass "$1: denied ($(tr '\n' ' ' <<<"$out" | cut -c1-110))"; fi
}

set_leader="{\"metadata\":{\"labels\":{\"$role\":\"leader\"}}}"
expect_allowed "1 add the leader label to a placement Pod" placement-a "$set_leader"
[ "$(label placement-a "$role")" = leader ] || fail "1 the label is not on the Pod"
expect_allowed "2 remove the leader label" placement-a "{\"metadata\":{\"labels\":{\"$role\":null}}}"
[ -z "$(label placement-a "$role")" ] || fail "2 the label is still on the Pod"
expect_denied "3 set the role label to another value" placement-a "{\"metadata\":{\"labels\":{\"$role\":\"standby\"}}}"
expect_denied "4a change another label" placement-a '{"metadata":{"labels":{"keep":"changed"}}}'
expect_denied "4b add another label" placement-a '{"metadata":{"labels":{"extra":"x"}}}'
expect_denied "4c remove another label" placement-a '{"metadata":{"labels":{"keep":null}}}'
expect_denied "4d change the component label" placement-a '{"metadata":{"labels":{"app.kubernetes.io/component":"other"}}}'
expect_denied "4e change a spec field" placement-a '{"spec":{"activeDeadlineSeconds":600}}'
expect_denied "4f change an annotation" placement-a '{"metadata":{"annotations":{"a":"b"}}}'
expect_denied "4g role label and another label together" placement-a "{\"metadata\":{\"labels\":{\"$role\":\"leader\",\"keep\":\"changed\"}}}"
expect_denied "5 patch a Pod that is not a placement service Pod" other-b "$set_leader"
if kubectl "${as[@]}" get pods >/dev/null 2>&1; then pass "6 list pods"; else fail "6 list pods"; fi
if kubectl "${as[@]}" delete pod placement-a >/dev/null 2>&1; then fail "the account can delete a Pod"; else pass "delete is denied"; fi

[ "$failures" -eq 0 ] || { echo "$failures check(s) failed" >&2; exit 1; }
echo "placement role label admission checks passed"
