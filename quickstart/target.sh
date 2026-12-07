#!/usr/bin/env bash
# Where the quickstart installs, and the record of what it created there. Sourced by
# quickstart.sh and uninstall.sh; it is not run on its own.
#
# The install offers every context in the user's kubeconfig plus "a new kind cluster",
# never installs into a context without an explicit choice, and writes a small state file
# (one line per thing it created) that uninstall.sh reads, so uninstall removes exactly
# what the install made and nothing else.

# shellcheck disable=SC2034 # TARGET_MODE and TARGET_CONTEXT are read by the sourcing script

# The Kubernetes version the quickstart needs: CloudNativePG mounts pgvector as an image volume.
QS_MIN_MAJOR=1
QS_MIN_MINOR=35

# Refuse with a message and exit 2 (the quickstart's code for "stopped before changing anything").
qs_die() { echo "quickstart: $*" >&2; exit 2; }

# ---- the state file -----------------------------------------------------------------------------
# key=value lines, read with sed and never sourced, so a hand-edited file cannot run code.

qs_state_dir() { printf '%s' "${KUBEMOOT_QUICKSTART_STATE_DIR:-${XDG_CONFIG_HOME:-$HOME/.config}/kubemoot/quickstart}"; }

# qs_state_file CONTEXT: one file per context the quickstart installed into.
qs_state_file() {
  local safe
  safe="$(printf '%s' "$1" | tr -c 'A-Za-z0-9._-' '_')"
  printf '%s/%s.state' "$(qs_state_dir)" "$safe"
}

# qs_state_all FILE KEY: every value recorded under KEY, one per line.
qs_state_all() { [ -r "$1" ] && sed -n "s/^$2=//p" "$1"; return 0; }

# qs_state_get FILE KEY: the first value recorded under KEY.
qs_state_get() { qs_state_all "$1" "$2" | head -n 1; }

# qs_state_add FILE KEY VALUE: record one more value, once.
qs_state_add() {
  mkdir -p "$(dirname "$1")"
  grep -qxF -- "$2=$3" "$1" 2>/dev/null || printf '%s=%s\n' "$2" "$3" >>"$1"
}

# qs_state_set_once FILE KEY VALUE: record a single-valued key; the first writer wins, so a rerun
# cannot turn "the quickstart created this cluster" into "the user did".
qs_state_set_once() {
  [ -n "$(qs_state_get "$1" "$2")" ] || qs_state_add "$1" "$2" "$3"
}

# ---- reading the user's contexts -----------------------------------------------------------------

# qs_load_contexts: fills QS_CONTEXTS (an array) from the kubeconfig; empty when there is none.
qs_load_contexts() {
  local name
  QS_CONTEXTS=()
  while IFS= read -r name; do
    [ -n "$name" ] && QS_CONTEXTS+=("$name")
  done < <(kubectl config get-contexts -o name 2>/dev/null || true)
  return 0
}

qs_context_exists() {
  local name
  for name in ${QS_CONTEXTS[@]+"${QS_CONTEXTS[@]}"}; do
    [ "$name" = "$1" ] && return 0
  done
  return 1
}

# qs_parse_choice INPUT COUNT: prints the entry number the answer names. An empty answer is
# entry 1 (the new kind cluster); anything else must be a number from 1 to COUNT.
qs_parse_choice() {
  local answer="${1//[[:space:]]/}" count="$2"
  [ -n "$answer" ] || answer=1
  [[ "$answer" =~ ^[0-9]+$ ]] || return 1
  [ "$answer" -ge 1 ] && [ "$answer" -le "$count" ] || return 1
  printf '%s' "$answer"
}

# qs_interactive: true when a person can answer a question.
qs_interactive() { [ -t 0 ] || [ "${QUICKSTART_INTERACTIVE:-}" = 1 ]; }

# qs_menu CURRENT: the numbered list of targets, entry 1 first.
qs_menu() {
  local current="$1" i=2 name marker
  printf 'Where should the Kubemoot quickstart install?\n'
  printf 'Current context: %s\n\n' "${current:-(none)}"
  printf '  1) a new kind cluster named %s (default)\n' "$KIND_NAME"
  for name in ${QS_CONTEXTS[@]+"${QS_CONTEXTS[@]}"}; do
    marker=""; [ "$name" = "$current" ] && marker=" (current)"
    printf '  %d) the existing context %s%s\n' "$i" "$name" "$marker"
    i=$((i + 1))
  done
  printf '\n'
}

# qs_ask: shows the menu, reads one answer, sets TARGET_MODE and TARGET_CONTEXT.
qs_ask() {
  local answer choice count=$(( ${#QS_CONTEXTS[@]} + 1 ))
  qs_menu "$(kubectl config current-context 2>/dev/null || true)"
  printf 'Choice [1]: '
  IFS= read -r answer || qs_die "no answer was given"
  choice="$(qs_parse_choice "$answer" "$count")" || qs_die "'$answer' is not a number from 1 to $count"
  if [ "$choice" -eq 1 ]; then TARGET_MODE=new; return; fi
  TARGET_MODE=existing
  TARGET_CONTEXT="${QS_CONTEXTS[$((choice - 2))]}"
}

# qs_choose_target: sets TARGET_MODE (new | existing) and, for existing, TARGET_CONTEXT.
# Uses REQ_CONTEXT, REQ_NEW_KIND and KIND_NAME. Never picks an existing context by default.
qs_choose_target() {
  TARGET_MODE=""; TARGET_CONTEXT=""
  qs_load_contexts
  if [ -n "$REQ_CONTEXT" ] && [ -n "$REQ_NEW_KIND" ]; then
    qs_die "--context and --new-kind exclude each other"
  fi
  if [ -n "$REQ_CONTEXT" ]; then
    qs_context_exists "$REQ_CONTEXT" || qs_die "no context named $REQ_CONTEXT in your kubeconfig (kubectl config get-contexts)"
    TARGET_MODE=existing; TARGET_CONTEXT="$REQ_CONTEXT"; return
  fi
  if [ -n "$REQ_NEW_KIND" ]; then TARGET_MODE=new; return; fi
  if [ "${#QS_CONTEXTS[@]}" -eq 0 ]; then
    echo "no kube contexts found: using a new kind cluster named $KIND_NAME"
    TARGET_MODE=new; return
  fi
  qs_interactive || qs_die "your kubeconfig has ${#QS_CONTEXTS[@]} context(s) and there is no terminal to ask on: pass --context NAME or --new-kind"
  qs_ask
}

# ---- what an existing cluster must offer ----------------------------------------------------------

# qs_server_version CONTEXT: prints MAJOR.MINOR of the API server; fails when it is unreachable.
qs_server_version() {
  kubectl --context "$1" version -o json 2>&1 | python3 -c '
import json, re, sys
try:
    v = json.load(sys.stdin)["serverVersion"]
except Exception:
    sys.exit(1)
print(v["major"] + "." + re.sub(r"\D", "", v["minor"]))'
}

# qs_installed_in CONTEXT: true when the Kubemoot CRDs or the operator release are there.
qs_installed_in() {
  local ctx="$1"
  kubectl --context "$ctx" get crd -o name 2>/dev/null | grep -q '\.kubemoot\.ai$' && return 0
  helm --kube-context "$ctx" status kubemoot-operator -n kubemoot >/dev/null 2>&1
}

# qs_check_version CONTEXT VERSION: appends to QS_MISSING when the cluster is too old.
qs_check_version() {
  local major="${2%%.*}" minor="${2#*.}"
  if [ "$major" -gt "$QS_MIN_MAJOR" ] || { [ "$major" -eq "$QS_MIN_MAJOR" ] && [ "$minor" -ge "$QS_MIN_MINOR" ]; }; then return 0; fi
  QS_MISSING+=("Kubernetes $QS_MIN_MAJOR.$QS_MIN_MINOR or later (the cluster runs $2; CloudNativePG mounts pgvector as an image volume)")
}

# qs_check_storage CONTEXT: appends to QS_MISSING when there is no default StorageClass.
qs_check_storage() {
  local defaults
  defaults="$(kubectl --context "$1" get storageclass \
    -o jsonpath='{range .items[*]}{.metadata.annotations.storageclass\.kubernetes\.io/is-default-class}{"\n"}{end}' 2>/dev/null || true)"
  grep -qx true <<<"$defaults" ||
    QS_MISSING+=("a default StorageClass (NATS and the vector store keep data on PersistentVolumeClaims)")
}

# qs_check_rbac CONTEXT: appends to QS_MISSING each permission the install needs and lacks.
qs_check_rbac() {
  local resource
  for resource in customresourcedefinitions.apiextensions.k8s.io namespaces clusterroles.rbac.authorization.k8s.io clusterrolebindings.rbac.authorization.k8s.io; do
    kubectl --context "$1" auth can-i create "$resource" >/dev/null 2>&1 ||
      QS_MISSING+=("permission to create ${resource%%.*} (the install creates CRDs, namespaces and the operator's cluster roles)")
  done
}

# qs_preflight CONTEXT: refuses (exit 2) when the context cannot take the install, naming why.
# Reads only; it changes nothing in the cluster.
qs_preflight() {
  local ctx="$1" version item
  version="$(qs_server_version "$ctx")" || qs_die "context $ctx is unreachable: no answer from its API server (kubectl --context $ctx version)"
  if qs_installed_in "$ctx" && ! qs_may_rerun "$ctx"; then
    qs_die "Kubemoot is already installed in context $ctx (its CRDs or the kubemoot-operator release exist). Nothing was changed. To remove an install this quickstart made: ./quickstart/uninstall.sh --context $ctx"
  fi
  QS_MISSING=()
  qs_check_version "$ctx" "$version"
  qs_check_storage "$ctx"
  qs_check_rbac "$ctx"
  [ "${#QS_MISSING[@]}" -eq 0 ] && return 0
  echo "quickstart: context $ctx is missing what the quickstart needs:" >&2
  for item in "${QS_MISSING[@]}"; do echo "  - $item" >&2; done
  exit 2
}

# qs_may_rerun CONTEXT: a rerun is allowed only into an install this quickstart recorded.
qs_may_rerun() { [ -n "${REQ_RERUN:-}" ] && [ -n "$(qs_state_get "$(qs_state_file "$1")" context)" ]; }

# ---- making the target ------------------------------------------------------------------------------

# qs_prepare_kind NAME: checks kind is usable and the name is free, before anything is recorded.
qs_prepare_kind() {
  command -v kind >/dev/null 2>&1 || qs_die "a new kind cluster needs kind (https://kind.sigs.k8s.io/docs/user/quick-start/#installation), which is not installed"
  if kind get clusters 2>/dev/null | grep -qx -- "$1"; then
    qs_die "a kind cluster named $1 already exists. To use it, choose its context (kind-$1); for another cluster pass --kind-name"
  fi
}

# qs_pin_context CONTEXT: every kubectl and helm after this talks to CONTEXT through a private
# kubeconfig, so the user's own current context is never changed by the quickstart.
qs_pin_context() {
  local file="$QS_TMP/kubeconfig"
  kubectl config view --minify --flatten --context "$1" >"$file" || qs_die "cannot read context $1 from your kubeconfig"
  chmod 600 "$file"
  export KUBECONFIG="$file"
}

# ---- recording what the install creates -------------------------------------------------------------

# qs_track_namespace NS: records NS when this install is the one that will create it.
qs_track_namespace() {
  kubectl get namespace "$1" >/dev/null 2>&1 || qs_state_add "$STATE_FILE" namespace "$1"
}

# qs_track_release NAME NAMESPACE: records a Helm release this install will create.
qs_track_release() {
  helm status "$1" -n "$2" >/dev/null 2>&1 || qs_state_add "$STATE_FILE" release "$1/$2"
}
