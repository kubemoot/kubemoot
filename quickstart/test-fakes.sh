#!/usr/bin/env bash
# Fake kubectl, helm and kind for the quickstart tests. Sourced by the *.test.sh files.
#
# make_fakes DIR creates DIR/bin (put it first on PATH) and DIR/fake, the cluster the fakes
# pretend to be. Edit that cluster with plain files:
#   contexts       one context name per line         current      the current context
#   unreachable    contexts whose API server is down  minor        server minor version (default 35)
#   crds           `kubectl get crd -o name` output   storage      default-class annotations, one per line
#   deny           `auth can-i` resources that answer no
#   namespaces     existing namespaces                 moots        existing Moots
#   releases       NAME/NAMESPACE of Helm releases     kind         names of kind clusters
#   marked_namespaces, marked_moots, marked_releases (NAME/NAMESPACE), marked_secrets:
#                  what carries the label kubemoot.ai/created-by=quickstart
#   uid.CONTEXT, server.CONTEXT   the cluster fingerprint of a context (default: made from its name)
#   meminfo        a /proc/meminfo (make_fakes exports QS_MEMINFO to it; default 32 GiB available)
#   vm_stat        what the fake `vm_stat` prints (macOS)      node_memory   allocatable memory per node, one per line
# Every call is appended to DIR/fake/log. A `kubectl get nodes` stops the script (exit 99)
# after printing STUB-PAST-TARGET, so a test of the target choice ends where the install begins.

make_fakes() {
  local dir="$1"
  mkdir -p "$dir/bin" "$dir/fake"
  : >"$dir/fake/log"
  cat >"$dir/bin/kubectl" <<'STUB'
#!/usr/bin/env bash
echo "kubectl $*" >>"$FAKE/log"
ctx="$(cat "$FAKE/current" 2>/dev/null || true)"
if [ -n "${KUBECONFIG:-}" ] && [ -r "$KUBECONFIG" ]; then ctx="$(sed -n 's/^current-context: //p' "$KUBECONFIG")"; fi
args=()
while [ $# -gt 0 ]; do
  case "$1" in
    --context) ctx="$2"; shift 2 ;;
    *) args+=("$1"); shift ;;
  esac
done
set -- "${args[@]}"
has() { grep -qxF -- "$1" "$FAKE/$2" 2>/dev/null; }
case "$1 $2" in
  "config get-contexts") cat "$FAKE/contexts" 2>/dev/null ;;
  "config current-context") echo "$ctx" ;;
  "config view")
    case "$*" in
      *jsonpath*) cat "$FAKE/server.$ctx" 2>/dev/null || printf 'https://%s.example.test:6443' "$ctx" ;;
      *) echo "current-context: $ctx" ;;
    esac ;;
  "version -o")
    if has "$ctx" unreachable; then echo "Unable to connect to the server" >&2; exit 1; fi
    printf '{"serverVersion":{"major":"1","minor":"%s+"}}\n' "$(cat "$FAKE/minor" 2>/dev/null || echo 35)" ;;
  "get crd") cat "$FAKE/crds" 2>/dev/null ;;
  "get storageclass") cat "$FAKE/storage" 2>/dev/null ;;
  "get moots")
    case "$*" in
      *" -l "*) sed 's|^|moot.kubemoot.ai/|' "$FAKE/marked_moots" 2>/dev/null ;;
      *) sed 's|^|moot.kubemoot.ai/|' "$FAKE/moots" 2>/dev/null ;;
    esac ;;
  "get namespace")
    case "$*" in
      *jsonpath*) cat "$FAKE/uid.$ctx" 2>/dev/null || printf 'uid-%s' "$ctx"; exit 0 ;;
      *" -l "*) sed 's|^|namespace/|' "$FAKE/marked_namespaces" 2>/dev/null; exit 0 ;;
    esac
    has "$3" namespaces; exit $? ;;
  "get secrets")
    case "$*" in
      *owner=helm,name=*)
        all="$*"
        rel="${all#*owner=helm,name=}"; rel="${rel%%,*}"
        ns="${all#*-n }"; ns="${ns%% *}"
        has "$rel/$ns" marked_releases && echo "secret/sh.helm.release.v1.$rel.v1" ;;
      *) sed 's|^|secret/|' "$FAKE/marked_secrets" 2>/dev/null ;;
    esac ;;
  "get moot") has "$3" moots; exit $? ;;
  "get secret") has "$3" secrets; exit $? ;;
  "auth can-i") if has "$4" deny; then echo no; exit 1; fi; echo yes ;;
  "get nodes")
    case "$*" in
      *jsonpath*) cat "$FAKE/node_memory" 2>/dev/null || echo 32Gi; exit 0 ;;
    esac
    echo STUB-PAST-TARGET; exit 99 ;;
esac
exit 0
STUB
  cat >"$dir/bin/helm" <<'STUB'
#!/usr/bin/env bash
echo "helm $*" >>"$FAKE/log"
args=()
while [ $# -gt 0 ]; do
  case "$1" in --kube-context) shift 2 ;; *) args+=("$1"); shift ;; esac
done
set -- "${args[@]}"
if [ "$1" = status ]; then grep -qxF -- "$2/$4" "$FAKE/releases" 2>/dev/null; exit $?; fi
exit 0
STUB
  cat >"$dir/bin/kind" <<'STUB'
#!/usr/bin/env bash
echo "kind $*" >>"$FAKE/log"
case "$1 $2" in
  "get clusters") cat "$FAKE/kind" 2>/dev/null ;;
  "create cluster") echo "$4" >>"$FAKE/kind" ;;
  "delete cluster") sed -i "/^$4\$/d" "$FAKE/kind" 2>/dev/null || true ;;
esac
exit 0
STUB
  cat >"$dir/bin/vm_stat" <<'STUB'
#!/usr/bin/env bash
cat "$FAKE/vm_stat" 2>/dev/null
STUB
  printf 'MemTotal:       65536000 kB\nMemAvailable:   33554432 kB\n' >"$dir/fake/meminfo"
  export QS_MEMINFO="$dir/fake/meminfo"
  chmod +x "$dir/bin/kubectl" "$dir/bin/helm" "$dir/bin/kind" "$dir/bin/vm_stat"
}
