#!/usr/bin/env bash
# Tests for uninstall.sh: the plan it reads from the state file, the order it runs it in, and
# what it never touches (a cluster or context the quickstart did not create, a Moot it did not
# make, anything at all without a record until it is told yes). kubectl, helm and kind are
# fakes (test-fakes.sh); nothing touches a cluster.
# Usage: bash quickstart/uninstall.test.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0
# shellcheck source-path=SCRIPTDIR source=test-fakes.sh
source "$here/test-fakes.sh"
make_fakes "$work"
export FAKE="$work/fake" KUBEMOOT_QUICKSTART_STATE_DIR="$work/state"
state="$work/state"
CRDS="customresourcedefinition.apiextensions.k8s.io/moots.kubemoot.ai
customresourcedefinition.apiextensions.k8s.io/crews.kubemoot.ai
customresourcedefinition.apiextensions.k8s.io/clusters.postgresql.cnpg.io"

reset() {
  : >"$FAKE/log"; rm -rf "$state"; mkdir -p "$state"
  printf 'alpha\nbeta\n' >"$FAKE/contexts"; echo alpha >"$FAKE/current"
  printf '%s\n' "$CRDS" >"$FAKE/crds"
  printf 'kubemoot\nnats\nollama\ncnpg-system\nhello\n' >"$FAKE/namespaces"
  printf 'nats/nats\ncnpg/cnpg-system\nkubemoot-operator/kubemoot\n' >"$FAKE/releases"
  printf 'hello\n' >"$FAKE/moots"; : >"$FAKE/kind"; : >"$FAKE/secrets"
}
# state_file CONTEXT CLUSTER_CREATED: a record of a full quickstart install.
state_file() {
  {
    printf 'context=%s\ncluster_created=%s\n' "$1" "$2"
    [ "$2" != true ] || printf 'kind_name=%s\n' "${1#kind-}"
    printf 'namespace=kubemoot\nnamespace=nats\nnamespace=ollama\nnamespace=cnpg-system\nnamespace=hello\n'
    printf 'moot=hello\ncrd_group=kubemoot.ai\nsecret=kubemoot/kubemoot-nats-trust\nmanifest=ollama.yaml\n'
    printf 'release=nats/nats\nrelease=cnpg/cnpg-system\nrelease=kubemoot-operator/kubemoot\n'
  } >"$state/$1.state"
}
check() { # name, wanted substring, output
  if grep -qF -- "$2" <<<"$3"; then echo "ok   $1"; else echo "FAIL $1: want [$2] in:"; echo "$3"; failures=$((failures + 1)); fi
}
absent() { # name, unwanted substring, output
  if grep -qF -- "$2" <<<"$3"; then echo "FAIL $1: found [$2] in:"; echo "$3"; failures=$((failures + 1)); else echo "ok   $1"; fi
}
# before NAME FIRST SECOND LOG: FIRST appears in LOG on an earlier line than SECOND.
before() {
  local a b
  a="$(grep -nF -- "$2" <<<"$4" | head -n 1 | cut -d: -f1)"; b="$(grep -nF -- "$3" <<<"$4" | head -n 1 | cut -d: -f1)"
  if [ -n "$a" ] && [ -n "$b" ] && [ "$a" -lt "$b" ]; then echo "ok   $1"; else echo "FAIL $1: [$2] ($a) not before [$3] ($b) in:"; echo "$4"; failures=$((failures + 1)); fi
}
run() { env PATH="$work/bin:$PATH" bash "$here/uninstall.sh" "$@" 2>&1 </dev/null && echo "rc=0" || echo "rc=$?"; }

# ---- the plan, from the record -----------------------------------------------------------------
reset; state_file beta false
out="$(run --plan)"
check "the one record is used without --context" "Uninstall plan for context beta" "$out"
check "the crew goes first" "delete-crew hello" "$out"
check "the Moot goes with its finalizer" "delete-moot hello" "$out"
before "the Moot goes before the operator" "delete-moot hello" "uninstall-release kubemoot-operator kubemoot" "$out"
before "the operator goes before NATS" "uninstall-release kubemoot-operator kubemoot" "uninstall-release nats nats" "$out"
before "the operator goes before CloudNativePG" "uninstall-release kubemoot-operator kubemoot" "uninstall-release cnpg cnpg-system" "$out"
before "the releases go before the CRDs" "uninstall-release nats nats" "delete-crds kubemoot.ai" "$out"
check "the CloudNativePG CRDs go when its release was the quickstart's" "delete-crds cnpg.io" "$out"
before "the CRDs go before the namespaces" "delete-crds kubemoot.ai" "delete-namespace nats" "$out"
check "the NATS trust Secret goes" "delete-secret kubemoot kubemoot-nats-trust" "$out"
check "the plan is a plan: nothing was deleted" "0" "$(grep -c -E '^(kubectl delete|helm uninstall|kind delete)' "$FAKE/log" || true)"
absent "a cluster the quickstart did not create is not in the plan" "kind-cluster" "$out"
check "the plan ends by dropping the record" "forget-record" "$out"

reset; state_file beta false
sed -i '/cnpg/d' "$state/beta.state"
out="$(run --plan)"
absent "a CloudNativePG the user had is left alone (release)" "uninstall-release cnpg" "$out"
absent "a CloudNativePG the user had is left alone (CRDs)" "delete-crds cnpg.io" "$out"
reset; state_file beta false
sed -i '/namespace=nats/d' "$state/beta.state"
out="$(run --plan)"
absent "a namespace that existed before is not deleted" "delete-namespace nats" "$out"

reset; state_file kind-demo true; printf 'alpha\nkind-demo\n' >"$FAKE/contexts"
out="$(run --plan)"
check "a kind cluster the quickstart made is deleted whole" "delete-kind-cluster demo" "$out"
absent "the contents of that cluster are not removed one by one" "uninstall-release" "$out"
out="$(run --plan --keep-cluster)"
absent "--keep-cluster keeps the cluster" "delete-kind-cluster" "$out"
check "--keep-cluster still removes the contents" "uninstall-release kubemoot-operator kubemoot" "$out"

# ---- running it ---------------------------------------------------------------------------------
reset; state_file beta false
out="$(run)"
log="$(cat "$FAKE/log")"
check "the run finishes" "uninstall: done" "$out"
check "the Moot delete waits on its finalizer" "kubectl delete moot hello --ignore-not-found --wait --timeout=600s" "$log"
before "the crew is deleted before the Moot" "delete crews.kubemoot.ai" "delete moot hello" "$log"
before "the Moot is deleted before the operator is uninstalled" "delete moot hello" "helm uninstall kubemoot-operator" "$log"
before "the operator is uninstalled before the CRDs are deleted" "helm uninstall kubemoot-operator" "delete customresourcedefinition" "$log"
check "the releases are waited on" "helm uninstall nats -n nats --wait --timeout 600s" "$log"
check "only the Kubemoot and CloudNativePG CRDs are deleted" "delete customresourcedefinition.apiextensions.k8s.io/moots.kubemoot.ai customresourcedefinition.apiextensions.k8s.io/crews.kubemoot.ai" "$log"
absent "no other kind of resource is deleted by a broad selector" "--all-namespaces" "$log"
absent "a cluster the quickstart did not create is never deleted" "kind delete" "$log"
absent "the user's context is never removed" "config delete-context" "$log"
check "the record is gone after a complete uninstall" "0" "$(find "$state" -name '*.state' | wc -l | tr -d ' ')"
check "no sleep is the way it waits" "0" "$(grep -c -E '^\s*sleep' "$here/uninstall.sh" || true)"

reset; state_file kind-demo true; printf 'demo\n' >"$FAKE/kind"; printf 'alpha\nkind-demo\n' >"$FAKE/contexts"
out="$(run)"
log="$(cat "$FAKE/log")"
check "a kind cluster the quickstart made is deleted" "kind delete cluster --name demo" "$log"
absent "deleting that cluster runs no Helm uninstall inside it" "helm uninstall" "$log"
check "its record is gone" "0" "$(find "$state" -name '*.state' | wc -l | tr -d ' ')"

reset; state_file kind-demo true; printf 'demo\n' >"$FAKE/kind"; echo alpha >"$FAKE/contexts"
out="$(run)"
check "a recorded kind cluster whose context left the kubeconfig is still removed" "kind delete cluster --name demo" "$(cat "$FAKE/log")"
reset; state_file beta false; echo alpha >"$FAKE/contexts"
out="$(run)"
check "a recorded existing context that is gone is refused" "record names no kind cluster to remove" "$out"
absent "nothing is deleted for a gone context" "kubectl delete" "$(cat "$FAKE/log")"

# ---- Moots the quickstart did not create ----------------------------------------------------------
reset; state_file beta false; printf 'hello\nteam-a\n' >"$FAKE/moots"
out="$(run)"
check "another Moot stops the uninstall, named" "Moots the quickstart did not create exist: team-a" "$out"
check "that stop exits 2" "rc=2" "$out"
absent "nothing was deleted before the stop" "kubectl delete" "$(cat "$FAKE/log")"
absent "nothing was uninstalled before the stop" "helm uninstall" "$(cat "$FAKE/log")"
out="$(run --include-others)"
check "--include-others deletes the other Moot too" "kubectl delete moot team-a" "$(cat "$FAKE/log")"

# ---- no record --------------------------------------------------------------------------------------
reset
out="$(run)"
check "without a record and a context it stops and says so" "no record of a quickstart install" "$out"
check "that stop exits 2" "rc=2" "$out"
absent "that stop deletes nothing" "kubectl delete" "$(cat "$FAKE/log")"

out="$(run --context beta --plan)"
check "without a record it finds what is there" "uninstall-release kubemoot-operator kubemoot" "$out"
check "without a record it finds the Moot" "delete-moot hello" "$out"
absent "without a record it never plans a cluster deletion" "kind-cluster" "$out"
reset
out="$(run --context beta)"
check "without a record and without a terminal it will not delete" "pass --yes" "$out"
absent "without a record it deleted nothing" "kubectl delete" "$(cat "$FAKE/log")"
reset
out="$(printf 'n\n' | env PATH="$work/bin:$PATH" QUICKSTART_INTERACTIVE=1 bash "$here/uninstall.sh" --context beta 2>&1)"
check "without a record it asks first" "Delete all of the above from context beta? [y/N]" "$out"
check "answering no deletes nothing" "Nothing was deleted." "$out"
absent "answering no ran no delete" "kubectl delete" "$(cat "$FAKE/log")"
reset
out="$(printf 'y\n' | env PATH="$work/bin:$PATH" QUICKSTART_INTERACTIVE=1 bash "$here/uninstall.sh" --context beta 2>&1)"
check "answering yes uninstalls what was found" "helm uninstall kubemoot-operator" "$(cat "$FAKE/log")"
absent "answering yes still never deletes a cluster" "kind delete" "$(cat "$FAKE/log")"
reset
out="$(run --context beta --yes)"
check "--yes uninstalls without asking" "uninstall: done" "$out"
reset; rm -f "$work/bin/kind"
state_file kind-demo true; printf 'alpha\nkind-demo\n' >"$FAKE/contexts"
out="$(env PATH="$work/bin:/usr/bin:/bin" bash "$here/uninstall.sh" 2>&1 || true)"
check "deleting a kind cluster without kind is refused before anything is removed" "needs kind" "$out"
make_fakes "$work"

# ---- several records ----------------------------------------------------------------------------------
reset; state_file beta false; state_file alpha false
out="$(run)"
check "two records need --context" "the quickstart is recorded in 2 contexts; name one with --context" "$out"
out="$(run --context alpha --plan)"
check "--context picks the record" "Uninstall plan for context alpha" "$out"

[ "$failures" -eq 0 ] || { echo "$failures failed"; exit 1; }
echo "all passed"
