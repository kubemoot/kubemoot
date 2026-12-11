#!/usr/bin/env bash
# Medium tier (not PR CI): proves on a real API server that a plain `helm uninstall` of the operator chart
# finishes while kubemoot.ai objects hold finalizers only the operator removes, and that it fails with a
# message, never hangs, when the operator is not running. The real operator image is not needed: a stand-in
# Deployment runs in its place and removes finalizers of objects being deleted, the one thing the hook relies on.
# Case 1: install, give the chart's EmbeddingModel (namespaced) and a MootArchetype (cluster scoped) a finalizer
# and add an EmbeddingModel of our own, helm uninstall with no flags: it must finish, with no kubemoot.ai object left.
# Case 2: the operator is stopped: helm uninstall must fail, the hook's log must name the objects left and say how
# to clear them, and clearing them by hand as the docs say lets helm uninstall --no-hooks finish.
# Creates a throwaway kind cluster with a throwaway KUBECONFIG and deletes both on exit. Builds the test-runner image
# (k8s/tests/Dockerfile) and the stand-in locally and loads them into kind; nothing is pushed.
# Needs kind, docker, helm, yq, kubectl. KIND_NODE_IMAGE picks the node image.
set -euo pipefail
# Every kubectl and helm call below uses this throwaway KUBECONFIG, set before any of them runs.
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
image="${KIND_NODE_IMAGE:-kindest/node:v1.31.4}"
cluster="uninstall-cleanup-$$"
ns=kubemoot
workdir="$(mktemp -d)"
export KUBECONFIG="$workdir/kubeconfig"
[ ! -e "$KUBECONFIG" ] || { echo "refusing to start: $KUBECONFIG exists" >&2; exit 1; }
runner=kubemoot.local/test-runner:local
standin=kubemoot.local/operator-standin:local

cleanup() { kind delete cluster --name "$cluster" >/dev/null 2>&1 || true; rm -rf "$workdir"; }
trap cleanup EXIT
fail() { echo "FAIL: $*" >&2; exit 1; }
pass() { echo "ok:   $*"; }

helm dependency build "$chart" >/dev/null
docker build -q -t "$runner" "$here/../../k8s/tests" >/dev/null
cat >"$workdir/standin.sh" <<'SH'
#!/bin/bash
# Stands in for the operator: removes the finalizers of kubemoot.ai objects that are being deleted.
export HOME=/tmp
kinds="$(kubectl api-resources --api-group=kubemoot.ai --verbs=list,patch -o name)"
while true; do
  for k in $kinds; do
    kubectl get "$k" -A --no-headers -o custom-columns='N:.metadata.namespace,M:.metadata.name,D:.metadata.deletionTimestamp' 2>/dev/null |
      awk '$3 != "<none>" {print $1, $2}' | while read -r n m; do
        if [ "$n" = "<none>" ]; then kubectl patch "$k" "$m" --type=merge -p '{"metadata":{"finalizers":null}}' >/dev/null 2>&1
        else kubectl patch "$k" "$m" -n "$n" --type=merge -p '{"metadata":{"finalizers":null}}' >/dev/null 2>&1; fi
      done
  done
  sleep 2
done
SH
cat >"$workdir/Dockerfile" <<EOD
FROM $runner
COPY standin.sh /standin.sh
ENTRYPOINT ["/bin/bash", "/standin.sh"]
EOD
docker build -q -t "$standin" "$workdir" >/dev/null
kind create cluster --name "$cluster" --image "$image" --wait 120s >/dev/null
kind load docker-image "$runner" "$standin" --name "$cluster" >/dev/null

install() {
  helm install kubemoot-operator "$chart" --namespace "$ns" --create-namespace \
    --set webhook.enabled=false --set image.repository="${standin%:*}" --set image.tag=local \
    --set uninstallCleanup.image="$runner" --set uninstallCleanup.timeoutSeconds=40 >/dev/null
  # The stand-in serves no health port, so the probes go; it is the process that clears finalizers.
  kubectl -n "$ns" patch deployment kubemoot-operator --type=json \
    -p '[{"op":"remove","path":"/spec/template/spec/containers/0/livenessProbe"},{"op":"remove","path":"/spec/template/spec/containers/0/readinessProbe"}]' >/dev/null
  kubectl -n "$ns" rollout status deployment/kubemoot-operator --timeout=120s >/dev/null
  # Finalizers only the operator removes, on objects the chart made and one of ours.
  kubectl apply -f - >/dev/null <<YAML
apiVersion: kubemoot.ai/v1alpha1
kind: EmbeddingModel
metadata:
  name: ours
  namespace: default
spec:
  model: nomic-embed-text
YAML
  kubectl -n "$ns" patch embeddingmodel nomic-embed --type=merge -p '{"metadata":{"finalizers":["kubemoot.ai/embeddingmodel-finalizer"]}}' >/dev/null
  kubectl -n default patch embeddingmodel ours --type=merge -p '{"metadata":{"finalizers":["kubemoot.ai/embeddingmodel-finalizer"]}}' >/dev/null
  kubectl patch mootarchetype consent-3 --type=merge -p '{"metadata":{"finalizers":["kubemoot.ai/test-finalizer"]}}' >/dev/null
}
# The hook's cluster-scoped access objects and its namespaced ones (labelled by the chart).
hook_sel="app.kubernetes.io/component=uninstall-cleanup,app.kubernetes.io/instance=kubemoot-operator"
hook_cluster() { kubectl get clusterrole,clusterrolebinding -l "$hook_sel" --no-headers 2>/dev/null | grep -c . || true; }
hook_namespaced() { kubectl -n "$ns" get job,serviceaccount -l "$hook_sel" --no-headers 2>/dev/null | grep -c . || true; }
left() { kubectl get embeddingmodels,mootarchetypes -A --no-headers 2>/dev/null | grep -c . || true; }

# Case 1: a plain helm uninstall finishes and leaves no kubemoot.ai object.
install
[ "$(left)" -ge 3 ] || fail "the install holds fewer objects than the test needs"
timeout 300 helm uninstall kubemoot-operator --namespace "$ns" --timeout 4m >/dev/null || fail "helm uninstall did not finish with the operator running"
[ "$(left)" = 0 ] || fail "kubemoot.ai objects are left after helm uninstall"
[ "$(hook_cluster)" = 0 ] || fail "the hook's ClusterRole or binding is left after a successful uninstall"
pass "helm uninstall finishes and removes every kubemoot.ai object while the operator runs, and its hook access objects"

# Case 2: the operator is stopped, so the finalizers stay.
install
kubectl -n "$ns" scale deployment/kubemoot-operator --replicas=0 >/dev/null
kubectl -n "$ns" wait --for=delete pod -l app.kubernetes.io/name=kubemoot-operator --timeout=60s >/dev/null 2>&1 || true
if timeout 300 helm uninstall kubemoot-operator --namespace "$ns" --timeout 4m >/dev/null 2>&1; then
  fail "helm uninstall finished with the operator stopped and finalizers left"
fi
log="$(kubectl -n "$ns" logs job/kubemoot-operator-uninstall 2>&1)"
grep -q 'still there' <<<"$log" || fail "the hook's log does not name what is left: $log"
grep -q 'nomic-embed' <<<"$log" && grep -q 'consent-3' <<<"$log" || fail "the hook's log misses an object: $log"
grep -q 'finalizers' <<<"$log" || fail "the hook's log does not say how to clear them"
pass "with the operator stopped the hook fails after its deadline and names what is left"
# A failed hook must leave no cluster-scoped access object: its ClusterRole may delete every kubemoot.ai object.
[ "$(hook_cluster)" = 0 ] || fail "the hook's ClusterRole or binding is left after the failed uninstall"
# The documented by-hand clearing, then the uninstall without hooks.
kubectl get embeddingmodels,mootarchetypes -A -o json |
  yq -p json -r '.items[] | .kind + " " + .metadata.name + " " + (.metadata.namespace // "")' |
  while read -r kind name n; do
    kubectl patch "$kind.kubemoot.ai" "$name" ${n:+-n "$n"} --type=merge -p '{"metadata":{"finalizers":null}}' >/dev/null
  done
timeout 120 helm uninstall kubemoot-operator --namespace "$ns" --no-hooks >/dev/null || fail "helm uninstall --no-hooks did not finish after clearing"
[ "$(left)" = 0 ] || fail "objects are left after clearing by hand"
pass "clearing finalizers by hand and uninstalling with --no-hooks finishes"
# The documented removal of what the failed hook left behind: its failed Job (kept for its log), in the namespace.
kubectl -n "$ns" delete job,serviceaccount -l "$hook_sel" >/dev/null
[ "$(hook_cluster)" = 0 ] || fail "the hook's ClusterRole or binding is left after --no-hooks"
kubectl -n "$ns" delete job,serviceaccount -l "$hook_sel" --ignore-not-found >/dev/null
[ "$(hook_namespaced)" = 0 ] || fail "the hook's namespaced objects are left after the documented removal"
pass "no hook ClusterRole or binding survives a failed uninstall or --no-hooks, and the documented removal clears the Job"
