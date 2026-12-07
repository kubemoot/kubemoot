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
#
# Usage: uninstall.sh [--context NAME] [--plan] [--yes] [--keep-cluster] [--include-others]
#   --context NAME     the context to remove from (needed when there is no record, or
#                      when several installs are recorded)
#   --plan             print what would be removed and stop
#   --yes              do not ask (a run without a record asks before deleting anything)
#   --keep-cluster     remove the contents of a kind cluster the quickstart created, but
#                      keep the cluster itself
#   --include-others   also delete Moots the quickstart did not create
#
# Without a record (the state file is gone) it finds the quickstart's releases, namespaces and
# Moot in the context you name, shows them, and asks before deleting anything. It never
# removes the cluster in that case.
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

# find_state: sets STATE_FILE to the record to use, or "" when there is none for REQ_CONTEXT.
find_state() {
  local dir file count=0 found=""
  STATE_FILE=""
  if [ -n "$REQ_CONTEXT" ]; then
    file="$(qs_state_file "$REQ_CONTEXT")"
    [ -r "$file" ] && STATE_FILE="$file"
    return 0
  fi
  dir="$(qs_state_dir)"
  for file in "$dir"/*.state; do
    [ -r "$file" ] || continue
    count=$((count + 1)); found="$file"
  done
  if [ "$count" -eq 1 ]; then STATE_FILE="$found"; return 0; fi
  if [ "$count" -gt 1 ]; then
    echo "uninstall: the quickstart is recorded in $count contexts; name one with --context:" >&2
    for file in "$dir"/*.state; do echo "  $(qs_state_get "$file" context)" >&2; done
    exit 2
  fi
  qs_die "no record of a quickstart install in $dir. To remove one without a record, name the context: --context NAME (you will be asked before anything is deleted)"
}

# discover_state FILE: with no record, builds one from what the quickstart's layout shows in
# the context. Every entry is something that exists now; the cluster is never an entry.
discover_state() {
  local file="$1" ns rel
  qs_state_add "$file" context "$REQ_CONTEXT"
  qs_state_add "$file" cluster_created false
  for rel in kubemoot-operator/kubemoot nats/nats cnpg/cnpg-system; do
    helm status "${rel%%/*}" -n "${rel#*/}" >/dev/null 2>&1 && qs_state_add "$file" release "$rel"
  done
  for ns in kubemoot nats ollama cnpg-system hello; do
    kubectl get namespace "$ns" >/dev/null 2>&1 && qs_state_add "$file" namespace "$ns"
  done
  kubectl get moot hello >/dev/null 2>&1 && qs_state_add "$file" moot hello
  kubectl get crd -o name 2>/dev/null | grep -q '\.kubemoot\.ai$' && qs_state_add "$file" crd_group kubemoot.ai
  kubectl get namespace ollama >/dev/null 2>&1 && qs_state_add "$file" manifest ollama.yaml
  kubectl get secret kubemoot-nats-trust -n kubemoot >/dev/null 2>&1 && qs_state_add "$file" secret kubemoot/kubemoot-nats-trust
  return 0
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
  others="$(other_moots "$file")"
  if [ -n "$others" ] && [ -z "$INCLUDE_OTHERS" ]; then
    echo "uninstall: Moots the quickstart did not create exist: $(echo "$others" | tr '\n' ' ')" >&2
    qs_die "deleting the CRDs would delete them; remove them first or pass --include-others"
  fi
  for item in $others; do echo "delete-moot $item"; done
  for item in $(qs_state_all "$file" moot); do echo "delete-crew $item"; echo "delete-moot $item"; done
  for item in $(plan_releases "$file"); do
    echo "uninstall-release ${item%%/*} ${item#*/}"
  done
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

# plan_cluster_scoped FILE: what remains once the releases are gone.
plan_cluster_scoped() {
  local file="$1" item
  for item in $(qs_state_all "$file" manifest); do echo "delete-manifest $item"; done
  for item in $(qs_state_all "$file" secret); do echo "delete-secret ${item%%/*} ${item#*/}"; done
  for item in $(qs_state_all "$file" crd_group); do echo "delete-crds $item"; done
  qs_state_all "$file" release | grep -qx 'cnpg/cnpg-system' && echo "delete-crds cnpg.io"
  for item in $(qs_state_all "$file" namespace); do echo "delete-namespace $item"; done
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
    ollama.yaml) kubectl delete deployment,service ollama -n ollama --ignore-not-found --wait "$(wait_arg)" ;;
    *) qs_die "internal: unknown manifest $1" ;;
  esac
}

delete_crds() { # GROUP
  local names
  names="$(kubectl get crd -o name 2>/dev/null | grep -- "\\.$1\$" || true)"
  [ -n "$names" ] || return 0
  # shellcheck disable=SC2086 # one CRD name per word
  kubectl delete $names --ignore-not-found --wait "$(wait_arg)"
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

# confirm_without_record: a run with no record asks before deleting anything.
confirm_without_record() {
  [ -z "$ASSUME_YES" ] || return 0
  qs_interactive || qs_die "there is no record of this install and no terminal to ask on; review with --plan, then pass --yes"
  printf 'Delete all of the above from context %s? [y/N] ' "$REQ_CONTEXT"
  local answer=""
  IFS= read -r answer || true
  case "$answer" in y | Y | yes | YES) return 0 ;; *) echo "Nothing was deleted."; exit 0 ;; esac
}

need_kind() { command -v kind >/dev/null 2>&1 || qs_die "removing the kind cluster needs kind, which is not installed"; }

# select_cluster: points kubectl and helm at the recorded context (or the named one).
select_cluster() {
  local ctx="$1"
  qs_load_contexts
  qs_context_exists "$ctx" || return 1
  qs_pin_context "$ctx"
}

main() {
  local line ctx kind_name nostate=""
  parse_args "$@"
  command -v kubectl >/dev/null 2>&1 || qs_die "missing tool: kubectl"
  command -v helm >/dev/null 2>&1 || qs_die "missing tool: helm"
  QS_TMP="$(mktemp -d)"
  trap 'rm -rf "$QS_TMP"' EXIT
  find_state
  if [ -z "$STATE_FILE" ]; then
    nostate=1
    STATE_FILE="$QS_TMP/discovered.state"
  fi
  ctx="${REQ_CONTEXT:-$(qs_state_get "$STATE_FILE" context)}"
  REQ_CONTEXT="$ctx"
  if select_cluster "$ctx"; then
    [ -z "$nostate" ] || discover_state "$STATE_FILE"
  else
    # The context is gone from the kubeconfig: only a recorded kind cluster can still be removed.
    [ -z "$nostate" ] || qs_die "no context named $ctx in your kubeconfig"
    kind_name="$(qs_state_get "$STATE_FILE" kind_name)"
    [ -n "$kind_name" ] || qs_die "context $ctx is not in your kubeconfig, and the record names no kind cluster to remove"
    echo "context $ctx is gone from your kubeconfig; only the kind cluster $kind_name can still be removed"
    KEEP_CLUSTER=""
  fi
  echo "Uninstall plan for context $ctx:"
  plan "$STATE_FILE" | tee "$QS_TMP/plan" | sed 's/^/  /'
  [ -z "$PLAN_ONLY" ] || exit 0
  if grep -q '^delete-kind-cluster' "$QS_TMP/plan"; then need_kind; fi
  [ -z "$nostate" ] || confirm_without_record
  while IFS= read -r line; do
    # shellcheck disable=SC2086 # an action line is a verb and its words
    apply_action $line
  done <"$QS_TMP/plan"
  echo "uninstall: done"
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then main "$@"; fi
