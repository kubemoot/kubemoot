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
  : >"$FAKE/marked_namespaces"; : >"$FAKE/marked_moots"; : >"$FAKE/marked_releases"; : >"$FAKE/marked_secrets"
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
    printf 'fingerprint_uid=uid-%s\nfingerprint_server=https://%s.example.test:6443\n' "$1" "$1"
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
# ask ANSWER ARGS...: a run at a terminal that answers one question.
ask() { local answer="$1"; shift; printf '%s\n' "$answer" | env PATH="$work/bin:$PATH" QUICKSTART_INTERACTIVE=1 bash "$here/uninstall.sh" "$@" 2>&1 && echo "rc=0" || echo "rc=$?"; }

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
check "a recorded run without a terminal or --yes will not delete" "needs your answer" "$out"
absent "that run deleted nothing" "kubectl delete" "$(cat "$FAKE/log")"
reset; state_file beta false
out="$(run --yes)"
log="$(cat "$FAKE/log")"
check "the run finishes" "uninstall: done" "$out"
check "the Moot delete waits on its finalizer" "kubectl delete moot hello --ignore-not-found --wait --timeout=600s" "$log"
before "the crew is deleted before the Moot" "delete crews.kubemoot.ai" "delete moot hello" "$log"
before "the Moot is deleted before the operator is uninstalled" "delete moot hello" "helm uninstall kubemoot-operator" "$log"
before "the operator is uninstalled before the CRDs are deleted" "helm uninstall kubemoot-operator" "delete customresourcedefinition" "$log"
check "the Ollama models volume is deleted with the Ollama objects" "kubectl delete pvc ollama-models -n ollama --ignore-not-found --wait" "$log"
check "the releases are waited on" "helm uninstall nats -n nats --wait --timeout 600s" "$log"
check "only the Kubemoot and CloudNativePG CRDs are deleted" "delete customresourcedefinition.apiextensions.k8s.io/moots.kubemoot.ai customresourcedefinition.apiextensions.k8s.io/crews.kubemoot.ai" "$log"
absent "no other kind of resource is deleted by a broad selector" "--all-namespaces" "$log"
absent "a cluster the quickstart did not create is never deleted" "kind delete" "$log"
absent "the user's context is never removed" "config delete-context" "$log"
check "the record is gone after a complete uninstall" "0" "$(find "$state" -name '*.state' | wc -l | tr -d ' ')"
check "no sleep is the way it waits" "0" "$(grep -c -E '^\s*sleep' "$here/uninstall.sh" || true)"

reset; state_file kind-demo true; printf 'demo\n' >"$FAKE/kind"; printf 'alpha\nkind-demo\n' >"$FAKE/contexts"
out="$(run --yes)"
log="$(cat "$FAKE/log")"
check "the plan warns that the cluster's whole contents go" "WARNING: deleting the kind cluster removes everything in it, including any workload added since the install" "$out"
check "a kind cluster the quickstart made is deleted" "kind delete cluster --name demo" "$log"
absent "deleting that cluster runs no Helm uninstall inside it" "helm uninstall" "$log"
check "its record is gone" "0" "$(find "$state" -name '*.state' | wc -l | tr -d ' ')"

reset; state_file kind-demo true; printf 'demo\n' >"$FAKE/kind"; echo alpha >"$FAKE/contexts"
out="$(run --yes)"
check "a gone kind context without a terminal is not deleted even with --yes" "needs your answer" "$out"
absent "nothing was deleted for it" "kind delete" "$(cat "$FAKE/log")"
out="$(ask y --yes)"
check "a gone kind context is deleted when a person confirms" "kind delete cluster --name demo" "$(cat "$FAKE/log")"
check "the confirmation names what goes" "WARNING: deleting the kind cluster removes everything in it" "$out"
reset; state_file kind-demo true; printf 'demo\n' >"$FAKE/kind"; echo alpha >"$FAKE/contexts"
out="$(ask n --yes)"
absent "answering no deletes no kind cluster" "kind delete" "$(cat "$FAKE/log")"
reset; state_file kind-demo true; echo alpha >"$FAKE/contexts"
out="$(run --yes)"
check "a gone kind context that kind does not list is not deleted" "kind does not list a cluster named demo" "$out"
reset; state_file beta false; echo alpha >"$FAKE/contexts"
out="$(run --yes)"
check "a recorded existing context that is gone is refused" "record names no kind cluster to remove" "$out"
absent "nothing is deleted for a gone context" "kubectl delete" "$(cat "$FAKE/log")"

# ---- Moots the quickstart did not create ----------------------------------------------------------
reset; state_file beta false; printf 'hello\nteam-a\n' >"$FAKE/moots"
out="$(run --yes)"
check "another Moot stops the uninstall, named" "Moots the quickstart did not create exist: team-a" "$out"
check "that stop exits 2" "rc=2" "$out"
absent "nothing was deleted before the stop" "kubectl delete" "$(cat "$FAKE/log")"
absent "nothing was uninstalled before the stop" "helm uninstall" "$(cat "$FAKE/log")"
out="$(run --include-others --yes)"
check "--include-others deletes the other Moot too" "kubectl delete moot team-a" "$(cat "$FAKE/log")"

# ---- no record --------------------------------------------------------------------------------------
# A shared cluster: it has namespaces, a Moot and releases with the quickstart's names that are the
# user's, and only some objects carry the quickstart's label.
reset
out="$(run)"
check "without a record and a context it stops and says so" "no record of a quickstart install" "$out"
check "that stop exits 2" "rc=2" "$out"
absent "that stop deletes nothing" "kubectl delete" "$(cat "$FAKE/log")"

# Unmarked namesakes only: nothing is the quickstart's.
out="$(run --context beta --yes)"
check "unlabelled namesakes are not the quickstart's" "nothing to delete" "$out"
absent "unlabelled namesakes are not deleted" "kubectl delete" "$(cat "$FAKE/log")"
absent "unlabelled releases are not uninstalled" "helm uninstall" "$(cat "$FAKE/log")"

# Some objects marked: only those are found.
reset
printf 'nats\nhello\n' >"$FAKE/marked_namespaces"; printf 'hello\n' >"$FAKE/marked_moots"; printf 'nats/nats\n' >"$FAKE/marked_releases"
out="$(run --context beta --plan)"
check "a labelled release is found" "uninstall-release nats nats" "$out"
check "a labelled namespace is found" "delete-namespace nats" "$out"
check "a labelled Moot is found" "delete-moot hello" "$out"
absent "an unlabelled release of the same kind of name is left" "uninstall-release kubemoot-operator" "$out"
absent "an unlabelled namespace of that name is left" "delete-namespace kubemoot" "$out"
absent "an unlabelled namespace of that name is left (cnpg)" "delete-namespace cnpg-system" "$out"
absent "without a record no CRD is ever planned" "delete-crds" "$out"
absent "without a record the cluster is never planned" "kind-cluster" "$out"
out="$(run --context beta --yes)"
check "--yes does not skip the question without a record" "needs your answer" "$out"
absent "so nothing was deleted" "kubectl delete" "$(cat "$FAKE/log")"
out="$(ask n --context beta --yes)"
check "a person is asked even with --yes" "Delete all of the above from context beta? [y/N]" "$out"
check "answering no deletes nothing" "Nothing was deleted." "$out"
absent "answering no ran no delete" "helm uninstall" "$(cat "$FAKE/log")"
out="$(ask y --context beta)"
check "answering yes removes the labelled release" "helm uninstall nats -n nats" "$(cat "$FAKE/log")"
check "answering yes removes the labelled namespace" "kubectl delete namespace nats" "$(cat "$FAKE/log")"
absent "answering yes leaves the unlabelled namespace" "kubectl delete namespace kubemoot" "$(cat "$FAKE/log")"
absent "answering yes deletes no CRD" "customresourcedefinition" "$(cat "$FAKE/log")"
absent "answering yes never deletes a cluster" "kind delete" "$(cat "$FAKE/log")"

# ---- the fingerprint ------------------------------------------------------------------------------------
reset; state_file beta false
sed -i 's/^fingerprint_uid=.*/fingerprint_uid=uid-another/' "$state/beta.state"
out="$(run --yes)"
check "another kube-system UID is refused, naming both" "Recorded: uid uid-another, server https://beta.example.test:6443. Live: uid uid-beta, server https://beta.example.test:6443" "$out"
check "a mismatch exits 2" "rc=2" "$out"
absent "a mismatch deletes nothing" "kubectl delete" "$(cat "$FAKE/log")"
absent "a mismatch uninstalls nothing" "helm uninstall" "$(cat "$FAKE/log")"
reset; state_file beta false
sed -i 's|^fingerprint_server=.*|fingerprint_server=https://old.example.test:6443|' "$state/beta.state"
out="$(run --yes)"
check "another server URL is refused" "Live: uid uid-beta, server https://beta.example.test:6443" "$out"
reset; state_file beta false
sed -i '/^fingerprint/d' "$state/beta.state"
out="$(run --yes)"
check "a record with no fingerprint is refused" "has no cluster fingerprint" "$out"
reset; state_file kind-demo true; printf 'demo\n' >"$FAKE/kind"; printf 'alpha\nkind-demo\n' >"$FAKE/contexts"
sed -i 's/^fingerprint_uid=.*/fingerprint_uid=uid-someone-elses/' "$state/kind-demo.state"
out="$(run --yes)"
check "the kind delete refuses a cluster whose fingerprint differs" "is not the cluster the quickstart installed into" "$out"
absent "so kind delete never runs" "kind delete" "$(cat "$FAKE/log")"
reset; state_file kind-demo true; printf 'demo\n' >"$FAKE/kind"; printf 'alpha\nkind-demo\n' >"$FAKE/contexts"
out="$(run --yes)"
check "the kind delete runs when the context is kind-NAME and the fingerprint matches" "kind delete cluster --name demo" "$(cat "$FAKE/log")"
reset; state_file kind-demo true; printf 'demo\n' >"$FAKE/kind"
sed -i 's/^kind_name=.*/kind_name=other/' "$state/kind-demo.state"
printf 'alpha\nkind-demo\n' >"$FAKE/contexts"
out="$(run --yes)"
check "a kind name that is not the context's is refused" "does not match context kind-demo" "$out"
absent "that deletes no kind cluster" "kind delete" "$(cat "$FAKE/log")"

# ---- hostile records ------------------------------------------------------------------------------------
hostile() { # name, line
  reset; state_file beta false; printf '%s\n' "$2" >>"$state/beta.state"
  out="$(run --yes)"
  check "$1: refused" "is not trusted" "$out"
  check "$1: exits 2" "rc=2" "$out"
  absent "$1: nothing deleted" "kubectl delete" "$(cat "$FAKE/log")"
  absent "$1: nothing uninstalled" "helm uninstall" "$(cat "$FAKE/log")"
}
hostile "a Moot named --all" "moot=--all"
hostile "a glob as a namespace" "namespace=*"
hostile "a namespace the quickstart never makes" "namespace=kube-system"
# shellcheck disable=SC2016 # the dollar sign is the point
hostile "a command substitution" 'namespace=$(touch /tmp/pwned)'
hostile "a CRD group that would match every CRD" "crd_group=io"
hostile "a release of another namespace" "release=evil/kube-system"
hostile "a secret elsewhere" "secret=kube-system/token"
hostile "an unknown key" "run=rm -rf /"
hostile "a line with no equals sign" "namespace"
hostile "a manifest path" "manifest=../../etc/passwd"
reset; state_file beta false; printf 'context=--all\n' >"$state/beta.state"
out="$(run --context beta --yes)"
check "a context beginning with a dash is refused" "is not trusted" "$out"
check "the uninstall script has no unquoted command substitution loop" "0" "$(grep -c -E 'for [a-z_]+ in \$\(' "$here/uninstall.sh" || true)"
check "the uninstall script does not word-split an action line" "0" "$(grep -c 'apply_action \$' "$here/uninstall.sh" || true)"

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
