#!/usr/bin/env bash
# Kubemoot quickstart uninstall: removes exactly what quickstart.sh created.
#
# quickstart.sh records what it creates in a state file under your config directory
# (target.sh). This script reads that record and removes, in this order: the starter crew,
# the Moot and its namespace (through the operator's finalizers; the script waits on the
# deletion finishing, not on a sleep), the Helm releases, the Ollama manifest, the NATS trust
# Secret, the Kubemoot and CloudNativePG CRDs, the namespaces the quickstart made, and
# last the kind cluster, only when the quickstart created it. A cluster the quickstart
# created is deleted whole instead, which removes everything inside it at once.
#
# It never deletes a cluster or context the quickstart did not create, and it leaves alone a
# Moot or a namespace it did not create (it stops and names them, unless --include-others).
# It acts only on a cluster whose fingerprint (the kube-system UID and the API server URL)
# matches the record, and it reads a record only when every value is one the quickstart makes.
#
# Usage: uninstall.sh [--context NAME] [--plan] [--yes] [--keep-cluster] [--include-others]
#   --context NAME     the context to remove from (needed when there is no record, or
#                      when several installs are recorded)
#   --plan             print what would be removed and stop
#   --yes              do not ask before running a recorded plan (never skips the question for
#                      a run without a record, or for a kind cluster whose context is gone)
#   --keep-cluster     remove the contents of a kind cluster the quickstart created, but
#                      keep the cluster itself
#   --include-others   also delete Moots the quickstart did not create
#
# Without a record (the state file is gone) it considers only objects carrying the label
# kubemoot.ai/created-by=quickstart, which the install puts on everything it creates, shows
# them, and always asks before deleting anything (--yes does not skip that question). It never
# deletes CRDs or the cluster in that case.
#
# Environment: UNINSTALL_TIMEOUT is the safety net in seconds for each deletion (default 600).

set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=target.sh
source "$HERE/target.sh"

REQ_CONTEXT=""
PLAN_ONLY=""
ASSUME_YES=""
KEEP_CLUSTER=""
INCLUDE_OTHERS=""
NOSTATE=""
UNINSTALL_TIMEOUT="${UNINSTALL_TIMEOUT:-600}"

usage() {
  sed -n '/^# Usage:/,/^# Without a record/p' "$0" | sed 's/^# \{0,1\}//'
  exit "${1:-2}"
}

parse_args() {
  while [ $# -gt 0 ]; do
    case "$1" in
      --plan) PLAN_ONLY=1; shift ;;
      --yes) ASSUME_YES=1; shift ;;
      --keep-cluster) KEEP_CLUSTER=1; shift ;;
      --include-others) INCLUDE_OTHERS=1; shift ;;
      --context)
        [ $# -ge 2 ] || { echo "uninstall: --context needs a value" >&2; usage 2; }
        REQ_CONTEXT="$2"; shift 2 ;;
      --context=*) REQ_CONTEXT="${1#*=}"; shift ;;
      -h | --help) usage 0 ;;
      *) echo "uninstall: unknown argument $1" >&2; usage 2 ;;
    esac
  done
}

# find_state: sets STATE_FILE to a validated record, or "" when there is none for REQ_CONTEXT.
find_state() {
  local dir file count=0 found=""
  STATE_FILE=""
  if [ -n "$REQ_CONTEXT" ]; then
    file="$(qs_state_file "$REQ_CONTEXT")"
    if [ -r "$file" ]; then qs_state_validate "$file"; STATE_FILE="$file"; fi
    return 0
  fi
  dir="$(qs_state_dir)"
  for file in "$dir"/*.state; do
    [ -r "$file" ] || continue
    qs_state_validate "$file"
    count=$((count + 1)); found="$file"
  done
  if [ "$count" -eq 1 ]; then STATE_FILE="$found"; return 0; fi
  if [ "$count" -gt 1 ]; then
    echo "uninstall: the quickstart is recorded in $count contexts; name one with --context:" >&2
    for file in "$dir"/*.state; do echo "  $(qs_state_get "$file" context)" >&2; done
    exit 2
  fi
  qs_die "no record of a quickstart install in $dir. To remove one without a record, name the context: --context NAME (only objects labelled $QS_LABEL_KEY=$QS_LABEL_VALUE are considered, and you are asked before anything is deleted)"
}

# marked KIND [kubectl args]: the names of the objects of KIND that carry the quickstart's label.
marked() {
  local kind="$1"
  shift
  kubectl get "$kind" "$@" -l "$QS_LABEL_KEY=$QS_LABEL_VALUE" -o name 2>/dev/null | sed 's|^.*/||'
}

# discover_state FILE: with no record, builds one from the objects that carry the quickstart's
# label. An unlabelled namesake is not an entry, and neither a CRD nor the cluster ever is.
discover_state() {
  local file="$1" ns rel
  qs_state_add "$file" context "$REQ_CONTEXT"
  qs_state_add "$file" cluster_created false
  for ns in kubemoot nats ollama cnpg-system hello; do
    marked namespace | grep -qx -- "$ns" && qs_state_add "$file" namespace "$ns"
  done
  for rel in kubemoot-operator/kubemoot nats/nats cnpg/cnpg-system; do
    helm_marked "${rel%%/*}" "${rel#*/}" && qs_state_add "$file" release "$rel"
  done
  marked moots | grep -qx hello && qs_state_add "$file" moot hello
  qs_state_all "$file" namespace | grep -qx ollama && qs_state_add "$file" manifest ollama.yaml
  if qs_state_all "$file" namespace | grep -qx kubemoot && marked secrets -n kubemoot | grep -qx kubemoot-nats-trust; then
    qs_state_add "$file" secret kubemoot/kubemoot-nats-trust
  fi
  return 0
}

# helm_marked NAME NAMESPACE: true when the release's Secrets carry the quickstart's label.
helm_marked() {
  kubectl get secrets -n "$2" -l "owner=helm,name=$1,$QS_LABEL_KEY=$QS_LABEL_VALUE" -o name 2>/dev/null | grep -q .
}

# other_moots FILE: the Moots in the cluster that FILE does not record, one per line.
other_moots() {
  local file="$1" name
  kubectl get moots -o name 2>/dev/null | while IFS= read -r name; do
    name="${name##*/}"
    qs_state_all "$file" moot | grep -qx -- "$name" || printf '%s\n' "$name"
  done
}

# plan FILE: prints one action per line, in the order they run.
plan() {
  local file="$1" item others
  if [ "$(qs_state_get "$file" cluster_created)" = true ] && [ -z "$KEEP_CLUSTER" ]; then
    echo "delete-kind-cluster $(qs_state_get "$file" kind_name)"
    echo "forget-record"
    return 0
  fi
  others=""
  [ -n "$NOSTATE" ] || others="$(other_moots "$file")"
  if [ -n "$others" ] && [ -z "$INCLUDE_OTHERS" ]; then
    echo "uninstall: Moots the quickstart did not create exist: $(echo "$others" | tr '\n' ' ')" >&2
    qs_die "deleting the CRDs would delete them; remove them first or pass --include-others"
  fi
  while IFS= read -r item; do [ -z "$item" ] || echo "delete-moot $item"; done <<<"$others"
  while IFS= read -r item; do
    [ -z "$item" ] || { echo "delete-crew $item"; echo "delete-moot $item"; }
  done < <(qs_state_all "$file" moot)
  while IFS= read -r item; do
    [ -z "$item" ] || echo "uninstall-release ${item%%/*} ${item#*/}"
  done < <(plan_releases "$file")
  plan_cluster_scoped "$file"
  echo "forget-record"
}

# plan_releases FILE: the recorded releases, the operator first (it must outlive the objects it
# tidies up, and the vector store is its release's).
plan_releases() {
  local rels
  rels="$(qs_state_all "$1" release)"
  grep '^kubemoot-operator/' <<<"$rels" || true
  grep -v '^kubemoot-operator/' <<<"$rels" || true
}

# plan_cluster_scoped FILE: what remains once the releases are gone. A run without a record
# never plans a CRD.
plan_cluster_scoped() {
  local file="$1" item
  while IFS= read -r item; do [ -z "$item" ] || echo "delete-manifest $item"; done < <(qs_state_all "$file" manifest)
  while IFS= read -r item; do
    [ -z "$item" ] || echo "delete-secret ${item%%/*} ${item#*/}"
  done < <(qs_state_all "$file" secret)
  if [ -z "$NOSTATE" ]; then
    while IFS= read -r item; do [ -z "$item" ] || echo "delete-crds $item"; done < <(qs_state_all "$file" crd_group)
    if qs_state_all "$file" release | grep -qx 'cnpg/cnpg-system'; then echo "delete-crds cnpg.io"; fi
  fi
  while IFS= read -r item; do [ -z "$item" ] || echo "delete-namespace $item"; done < <(qs_state_all "$file" namespace)
  return 0
}

# ---- doing it ------------------------------------------------------------------------------------

wait_arg() { printf -- '--timeout=%ss' "$UNINSTALL_TIMEOUT"; }

has_crd() { kubectl get crd -o name 2>/dev/null | grep -qx -- "customresourcedefinition.apiextensions.k8s.io/$1"; }

# delete_crew NS: the crew's objects, while the operator is still there to tidy up after them.
delete_crew() {
  has_crd crews.kubemoot.ai || return 0
  kubectl get namespace "$1" >/dev/null 2>&1 || return 0
  kubectl delete crews.kubemoot.ai,agents.kubemoot.ai,promptmodules.kubemoot.ai --all -n "$1" --ignore-not-found --wait "$(wait_arg)"
}

# delete_moot NAME: the Moot has a finalizer; the operator removes its namespace and then the
# finalizer, so the delete returns when that is finished.
delete_moot() {
  has_crd moots.kubemoot.ai || return 0
  kubectl delete moot "$1" --ignore-not-found --wait "$(wait_arg)"
}

# delete_manifest FILE: the objects of a quickstart manifest, never its Namespace (that is a
# separate recorded entry, kept when it existed before the install).
delete_manifest() {
  case "$1" in
    ollama.yaml)
      kubectl delete deployment,service ollama -n ollama --ignore-not-found --wait "$(wait_arg)"
      # the models volume goes with the install (the volume it bound follows its reclaim policy)
      kubectl delete pvc ollama-models -n ollama --ignore-not-found --wait "$(wait_arg)" ;;
    *) qs_die "internal: unknown manifest $1" ;;
  esac
}

# delete_crds GROUP: every CRD of an allowed group (kubemoot.ai, cnpg.io).
delete_crds() {
  local name
  local -a names=()
  while IFS= read -r name; do
    [ -z "$name" ] || names+=("$name")
  done < <(kubectl get crd -o name 2>/dev/null | grep -E -- "\\.${1//./\\.}\$" || true)
  [ "${#names[@]}" -gt 0 ] || return 0
  kubectl delete "${names[@]}" --ignore-not-found --wait "$(wait_arg)"
}

uninstall_release() { # NAME NAMESPACE
  helm status "$1" -n "$2" >/dev/null 2>&1 || return 0
  helm uninstall "$1" -n "$2" --wait --timeout "${UNINSTALL_TIMEOUT}s"
}

# apply_action VERB ARGS...: one line of the plan.
apply_action() {
  local verb="$1"; shift
  echo "-> $verb $*"
  case "$verb" in
    delete-crew) delete_crew "$1" ;;
    delete-moot) delete_moot "$1" ;;
    uninstall-release) uninstall_release "$1" "$2" ;;
    delete-manifest) delete_manifest "$1" ;;
    delete-secret) kubectl delete secret "$2" -n "$1" --ignore-not-found ;;
    delete-crds) delete_crds "$1" ;;
    delete-namespace) kubectl delete namespace "$1" --ignore-not-found --wait "$(wait_arg)" ;;
    delete-kind-cluster) kind delete cluster --name "$1" ;;
    forget-record) rm -f "$STATE_FILE" ;;
    *) qs_die "internal: unknown action $verb" ;;
  esac
}

# confirm PROMPT ALWAYS WHY: asks; ALWAYS=1 means --yes does not answer for you.
confirm() {
  local answer=""
  if [ -z "$2" ] && [ -n "$ASSUME_YES" ]; then return 0; fi
  qs_interactive || qs_die "$3 needs your answer and there is no terminal to ask on; review it with --plan and run it from a terminal"
  printf '%s [y/N] ' "$1"
  IFS= read -r answer || true
  case "$answer" in y | Y | yes | YES) return 0 ;; *) echo "Nothing was deleted."; exit 0 ;; esac
}

need_kind() { command -v kind >/dev/null 2>&1 || qs_die "removing the kind cluster needs kind, which is not installed"; }

# select_cluster: points kubectl and helm at the recorded context (or the named one).
select_cluster() {
  qs_load_contexts
  qs_context_exists "$1" || return 1
  qs_pin_context "$1"
}

# gone_cluster: the recorded context is no longer in the kubeconfig. Only a kind cluster the
# quickstart made can still be removed, and only when kind itself still lists it.
gone_cluster() {
  local ctx="$1" kind_name
  [ -z "$NOSTATE" ] || qs_die "no context named $ctx in your kubeconfig"
  kind_name="$(qs_state_get "$STATE_FILE" kind_name)"
  [ -n "$kind_name" ] || qs_die "context $ctx is not in your kubeconfig, and the record names no kind cluster to remove"
  need_kind
  kind get clusters 2>/dev/null | grep -qx -- "$kind_name" ||
    qs_die "context $ctx is not in your kubeconfig and kind does not list a cluster named $kind_name; delete the record $STATE_FILE if it is stale"
  echo "context $ctx is gone from your kubeconfig; kind lists the cluster $kind_name"
  KEEP_CLUSTER=""
  KIND_GONE=1
}

main() {
  local ctx line need_always=""
  local -a words
  KIND_GONE=""
  parse_args "$@"
  command -v kubectl >/dev/null 2>&1 || qs_die "missing tool: kubectl"
  command -v helm >/dev/null 2>&1 || qs_die "missing tool: helm"
  QS_TMP="$(mktemp -d)"
  trap 'rm -rf "$QS_TMP"' EXIT
  find_state
  if [ -z "$STATE_FILE" ]; then NOSTATE=1; STATE_FILE="$QS_TMP/discovered.state"; fi
  ctx="${REQ_CONTEXT:-$(qs_state_get "$STATE_FILE" context)}"
  REQ_CONTEXT="$ctx"
  if select_cluster "$ctx"; then
    if [ -n "$NOSTATE" ]; then discover_state "$STATE_FILE"; else qs_check_fingerprint "$STATE_FILE" "$ctx"; fi
  else
    gone_cluster "$ctx"
  fi
  echo "Uninstall plan for context $ctx:"
  plan "$STATE_FILE" | tee "$QS_TMP/plan" | sed 's/^/  /'
  if grep -q '^delete-kind-cluster' "$QS_TMP/plan"; then
    echo "WARNING: deleting the kind cluster removes everything in it, including any workload added since the install."
  fi
  if [ -n "$NOSTATE" ] && ! grep -q -v '^forget-record$' "$QS_TMP/plan"; then
    echo "Nothing in context $ctx carries $QS_LABEL_KEY=$QS_LABEL_VALUE; nothing to delete."
    exit 0
  fi
  [ -z "$PLAN_ONLY" ] || exit 0
  if grep -q '^delete-kind-cluster' "$QS_TMP/plan"; then need_kind; fi
  if [ -n "$NOSTATE" ] || [ -n "$KIND_GONE" ]; then need_always=1; fi
  confirm "Delete all of the above from context $ctx?" "$need_always" "this uninstall"
  while IFS= read -r line; do
    read -r -a words <<<"$line"
    apply_action "${words[@]}"
  done <"$QS_TMP/plan"
  echo "uninstall: done"
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then main "$@"; fi
