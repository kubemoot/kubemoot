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

# ---- the memory the install needs: the ONE place it is named --------------------------------------
# QS_BASE_MEMORY_MIB is what the cluster needs WITHOUT a model server: the kind node (its
# Kubernetes system pods and runtime), the operator, the placement service, the dashboard, NATS,
# CloudNativePG with the vector store, and the starter crew. It is the number for an install whose
# model server runs outside the cluster (a host Ollama or vLLM). QS_CPU_MODEL_MIB is what the CPU
# Ollama of this quickstart adds (the memory limit in ollama.yaml: a larger QUICKSTART_MODEL may use
# up to it; the default model needs about 5 GiB with its 32768-token context window by models.yaml's formula). How the base was measured is in
# quickstart/README.md ("How much memory it needs"); change both together.
QS_BASE_MEMORY_MIB=3072
QS_CPU_MODEL_MIB=6144

# qs_gb MIB: "12.3 GB" from a number of MiB.
qs_gb() { awk -v m="$1" 'BEGIN { printf "%.1f GB", m / 1024 }'; }

# qs_os: linux, wsl or macos. Inside WSL the WSL VM's memory (its .wslconfig limit) is what counts,
# and /proc/meminfo reports exactly that.
qs_os() {
  case "${QS_UNAME:-$(uname -s)}" in
    Darwin) echo macos ;;
    Linux) if grep -qi microsoft "${QS_PROC_VERSION:-/proc/version}" 2>/dev/null; then echo wsl; else echo linux; fi ;;
    *) echo other ;;
  esac
}

# qs_free_memory_mib: the memory a new process can use now, in MiB (Linux and WSL: MemAvailable;
# macOS: the free, inactive and speculative pages of vm_stat). Prints nothing when it cannot tell.
qs_free_memory_mib() {
  if [ "$(qs_os)" = macos ]; then
    vm_stat 2>/dev/null | awk '
      /page size of/ { gsub(/[^0-9]/, "", $8); size = $8 }
      /^Pages (free|inactive|speculative):/ { gsub(/\./, "", $3); pages += $3 }
      END { if (size > 0) printf "%d", pages * size / 1048576 }'
  else
    awk '/^MemAvailable:/ { printf "%d", $2 / 1024 }' "${QS_MEMINFO:-/proc/meminfo}" 2>/dev/null
  fi
}

# qs_allocatable_mib CONTEXT: the memory the cluster's nodes can give pods, in MiB. Prints nothing when
# the nodes cannot be read or a quantity is not understood.
qs_allocatable_mib() {
  kubectl --context "$1" get nodes -o jsonpath='{range .items[*]}{.status.allocatable.memory}{"\n"}{end}' 2>/dev/null |
    python3 -c '
import re, sys
unit = {"": 1, "m": 0.001, "Ki": 1024, "Mi": 1024**2, "Gi": 1024**3, "Ti": 1024**4, "k": 1000, "M": 1000**2, "G": 1000**3, "T": 1000**4}
total = 0
for line in sys.stdin:
    if not line.strip():
        continue
    m = re.fullmatch(r"(\d+(?:\.\d+)?)([A-Za-z]*)", line.strip())
    if not m or m.group(2) not in unit:
        sys.exit(0)  # a quantity it cannot read: say nothing, so the caller goes on instead of refusing
    total += float(m.group(1)) * unit[m.group(2)]
if total > 0:
    print(int(total // 1048576))'
}

# qs_check_memory MODE CONTEXT: stops (exit 2, before anything is changed) when there is too little
# memory for the base plus the CPU model. MODE new counts this machine's free memory (the kind node
# runs here); MODE existing counts the allocatable memory of that context's nodes. When the memory
# cannot be read it says so and goes on.
qs_check_memory() {
  local mode="$1" ctx="$2" need=$((QS_BASE_MEMORY_MIB + QS_CPU_MODEL_MIB)) have what
  if [ "$mode" = existing ]; then
    have="$(qs_allocatable_mib "$ctx")"; what="allocatable on the nodes of $ctx"
  else
    have="$(qs_free_memory_mib)"; what="free on this machine"
  fi
  if [ -z "$have" ]; then echo "quickstart: cannot read how much memory is $what; going on" >&2; return 0; fi
  if [ "$have" -ge "$need" ]; then echo "memory: $(qs_gb "$have") $what; the install needs at least $(qs_gb "$need")"; return 0; fi
  echo "quickstart: not enough memory: $(qs_gb "$have") $what, and the install needs at least $(qs_gb "$need"). Nothing was changed." >&2
  case "$(qs_os)" in
    wsl) echo "  Raise the WSL memory limit: in %UserProfile%\\.wslconfig under [wsl2] set memory=12GB, run 'wsl --shutdown' in Windows, and open WSL again." >&2 ;;
    macos) echo "  Close other apps. Docker Desktop's own memory limit (Settings > Resources) is not read here; make sure it is at least $(qs_gb "$need") too." >&2 ;;
    *) echo "  Close other applications to free memory." >&2 ;;
  esac
  echo "  Or run again and choose an existing context that has the room (or pass --context NAME)." >&2
  exit 2
}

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

# qs_in_list VALUE ITEM...: true when VALUE is one of the items.
qs_in_list() {
  local value="$1" item
  shift
  for item in "$@"; do [ "$item" = "$value" ] && return 0; done
  return 1
}

# qs_value_ok KEY VALUE: whether the record may hold VALUE under KEY. The quickstart creates a
# fixed set of things, so a record may name only those: a hand-edited or hostile file cannot make
# the uninstall delete a namespace, release, Moot or CRD group the install never touched.
qs_value_ok() {
  local key="$1" value="$2" server_re='^https?://[][A-Za-z0-9._:-]+(/[A-Za-z0-9._~/-]*)?$'
  case "$key" in
    context) [[ "$value" =~ ^[A-Za-z0-9][A-Za-z0-9._:@/+=-]*$ ]] ;;
    cluster_created) qs_in_list "$value" true false ;;
    kind_name) [[ "$value" =~ ^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$ ]] ;;
    namespace) qs_in_list "$value" kubemoot nats ollama cnpg-system hello ;;
    moot) [ "$value" = hello ] ;;
    release) qs_in_list "$value" nats/nats cnpg/cnpg-system kubemoot-operator/kubemoot ;;
    secret) [ "$value" = kubemoot/kubemoot-nats-trust ] ;;
    crd_group) qs_in_list "$value" kubemoot.ai cnpg.io ;;
    manifest) [ "$value" = ollama.yaml ] ;;
    version) [[ "$value" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$ ]] ;;
    optin) qs_in_list "$value" source allow-unsigned insecure-registry manifests-dir ;;
    fingerprint_uid) [[ "$value" =~ ^[A-Za-z0-9-]{1,64}$ ]] ;;
    fingerprint_server) [[ "$value" =~ $server_re ]] ;;
    *) return 1 ;;
  esac
}

# qs_state_validate FILE: exits 2 unless every line is a known key with an allowed value, and a
# kind cluster name agrees with its context. Nothing in a record is used before this passes.
qs_state_validate() {
  local line key value n=0 context kind
  while IFS= read -r line || [ -n "$line" ]; do
    n=$((n + 1)); key="${line%%=*}"; value="${line#*=}"
    if [ "$key" = "$line" ] || ! qs_value_ok "$key" "$value"; then
      qs_die "the record $1 is not trusted (line $n: '$line'); nothing was changed. Fix the file or delete it"
    fi
  done <"$1"
  context="$(qs_state_get "$1" context)"; kind="$(qs_state_get "$1" kind_name)"
  if [ -n "$kind" ] && [ "$context" != "kind-$kind" ]; then
    qs_die "the record $1 is not trusted (kind cluster $kind does not match context $context); nothing was changed"
  fi
}

# ---- which cluster this is ----------------------------------------------------------------------------

# qs_live_fingerprint [CONTEXT]: prints "UID SERVER", the kube-system namespace UID and the API
# server URL, so a context name that now points elsewhere is noticed.
qs_live_fingerprint() {
  local uid server
  local -a ctxarg=()
  [ -z "${1:-}" ] || ctxarg=(--context "$1")
  uid="$(kubectl ${ctxarg[@]+"${ctxarg[@]}"} get namespace kube-system -o jsonpath='{.metadata.uid}' 2>/dev/null)" || return 1
  server="$(kubectl ${ctxarg[@]+"${ctxarg[@]}"} config view --minify -o jsonpath='{.clusters[0].cluster.server}' 2>/dev/null)" || return 1
  [ -n "$uid" ] && [ -n "$server" ] || return 1
  printf '%s %s' "$uid" "$server"
}

# qs_record_fingerprint FILE: records the live cluster's fingerprint (the first one wins).
qs_record_fingerprint() {
  local live
  live="$(qs_live_fingerprint)" || qs_die "cannot read the cluster's fingerprint (namespace kube-system)"
  qs_state_set_once "$1" fingerprint_uid "${live%% *}"
  qs_state_set_once "$1" fingerprint_server "${live#* }"
}

# qs_check_fingerprint FILE [CONTEXT]: exits 2 unless the live cluster is the recorded one.
qs_check_fingerprint() {
  local want_uid want_server live
  want_uid="$(qs_state_get "$1" fingerprint_uid)"; want_server="$(qs_state_get "$1" fingerprint_server)"
  [ -n "$want_uid" ] && [ -n "$want_server" ] ||
    qs_die "the record $1 has no cluster fingerprint, so it cannot be tied to this cluster; nothing was changed"
  live="$(qs_live_fingerprint "${2:-}")" || qs_die "cannot read the live cluster's fingerprint (namespace kube-system); nothing was changed"
  [ "$live" = "$want_uid $want_server" ] ||
    qs_die "context ${2:-(current)} is not the cluster the quickstart installed into. Recorded: uid $want_uid, server $want_server. Live: uid ${live%% *}, server ${live#* }. Nothing was changed"
}

# ---- marking what the install creates -----------------------------------------------------------------
# Every namespace, Helm release (its release Secrets), the Moot and the crew carry this label, so
# an uninstall with no record can tell the quickstart's objects from a namesake of the user's.
QS_LABEL_KEY=kubemoot.ai/created-by
QS_LABEL_VALUE=quickstart

# qs_mark KIND NAME [kubectl args]: labels one object.
qs_mark() { kubectl label "$@" "$QS_LABEL_KEY=$QS_LABEL_VALUE" --overwrite >/dev/null; }

# qs_mark_namespaces: labels the namespaces the record says this install created.
qs_mark_namespaces() {
  local ns
  while IFS= read -r ns; do
    if kubectl get namespace "$ns" >/dev/null 2>&1; then qs_mark namespace "$ns"; fi
  done < <(qs_state_all "$STATE_FILE" namespace)
}

# qs_mark_release NAME NAMESPACE: labels the Secrets Helm keeps for the release.
qs_mark_release() {
  qs_mark secrets -n "$2" -l "owner=helm,name=$1"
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

# qs_may_rerun CONTEXT: a rerun is allowed only into an install this quickstart recorded, and
# only into the same cluster: the record's fingerprint must match the live one (it stops, naming
# both, when a context name now points at another cluster).
qs_may_rerun() {
  local file
  file="$(qs_state_file "$1")"
  { [ -n "${REQ_RERUN:-}" ] && [ -r "$file" ]; } || return 1
  qs_state_validate "$file"
  qs_check_fingerprint "$file" "$1"
}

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
