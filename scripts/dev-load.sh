#!/usr/bin/env bash
# Try a change to a Go component in a local kind cluster that `kubectl kmoot install` made, in one to
# two minutes: build the image with ko, load it into the kind nodes, point the deployment at
# it and wait for the rollout. No registry, no Dockerfile, no push to main.
#
# Usage: scripts/dev-load.sh COMPONENT [--kind-name NAME] [--namespace NS] [--timeout 3m]
#   COMPONENT     one of the components in the table below
#   --kind-name   the kind cluster (default kubemoot, the name `kind create cluster` gives
#                 `kubectl kmoot install` clusters)
#   --namespace   the namespace the operator chart is installed in (default kubemoot)
#   --timeout     how long `kubectl rollout status` waits (default 3m), a safety net
#
# Needs: ko (see KO_VERSION), kind, kubectl, docker, and Go 1.27+ (ko builds with it).
#
# The kubeconfig comes from `kind get kubeconfig` into a private temp file, removed on exit,
# so the user's own kubeconfig and current context are never read or changed. That also makes
# it work from WSL when the cluster was made from PowerShell: Docker Desktop is shared, and
# kind asks Docker, not the Windows kubeconfig.
#
# DISPOSABLE CLUSTERS ONLY. `kubectl set image` below is deliberately imperative: this is a
# throwaway local trial cluster, not GitOps-managed. On the homelab, or any cluster Flux or
# Argo manages, a live patch is reconciled away and the right path is a pull request. Do not
# copy this pattern there. The script refuses anything that is not a kind cluster.
set -euo pipefail

# The newest ko release when this script was written; bump it deliberately.
KO_VERSION="v0.19.1"
# The base image of the real build is the Paketo static run image (no libc, no shell, a
# non-root user). The closest base ko can use is distroless static, non-root. The binary is
# static in both, and the real image's entrypoint is the binary too, so deployment args match.
KO_BASE_IMAGE="gcr.io/distroless/static:nonroot"

# The Go components the operator chart deploys as a fixed Deployment.
# Columns: component|module dir|main package|deployment|container
# The deployment name is the chart's fullname for the release kubectl kmoot install uses
# (kubemoot-operator). Neither component needs kodata: the operator's one go:embed (the OMPI
# JSON schemas) is compiled into the binary.
TABLE="operator|operator|./cmd|kubemoot-operator|manager
crew-liaison|crew-liaison|.|kubemoot-operator-liaison|crew-liaison"

# Components this script does not handle, with the reason. Component|reason.
REFUSED="agent-runtime|a Java native image; use the CI path (push a branch, merge, and the rc deploys)
placement-service|a Java native image; use the CI path (push a branch, merge, and the rc deploys)
indexer|a Java native image; use the CI path (push a branch, merge, and the rc deploys)
query-service|a Java native image; use the CI path (push a branch, merge, and the rc deploys)
mcp-gateway|a Java native image; use the CI path (push a branch, merge, and the rc deploys)
dashboard|a SvelteKit app, not Go; use the CI path
discussion-gateway|created per crew by the operator from KubemootConfig images, not a fixed Deployment; use the CI path
fitness-runner|run as Jobs by the operator from KubemootConfig images; use the CI path
mcp-bridge|injected by the operator as a sidecar; use the CI path
agent-sidecar|injected by the operator as a sidecar; use the CI path
accelerator-mcp|an MCPServer the operator reconciles, which would undo a set image; use the CI path
moot-store|created by the operator, which would undo a set image; use the CI path
query-service-go|created by the operator, which would undo a set image; use the CI path
workspace-access|created by the operator, which would undo a set image; use the CI path
scheduling-mcp|created by the operator, which would undo a set image; use the CI path
code-sandbox|created by the operator, which would undo a set image; use the CI path"

# The temp kubeconfig; global so the EXIT trap still sees it after main returns.
kc=""

die() { echo "dev-load: $*" >&2; exit 2; }

known_components() { printf '%s\n' "$TABLE" | cut -d'|' -f1 | paste -sd' ' -; }

usage() {
  echo "usage: scripts/dev-load.sh COMPONENT [--kind-name NAME] [--namespace NS] [--timeout 3m]" >&2
  echo "known components: $(known_components)" >&2
}

# lookup TABLE KEY: the rest of the row whose first column is KEY, or nothing.
lookup() {
  printf '%s\n' "$1" | awk -F'|' -v k="$2" '$1 == k { sub(/^[^|]*\|/, ""); print; exit }'
}

# image_tag: the short git sha plus -dev. A dirty tree adds a hash of the uncommitted diff, so
# a second try with the same sha is a new tag: `set image` to an unchanged tag would not
# restart the pods.
image_tag() {
  local root="$1" sha dirty=""
  sha="$(git -C "$root" rev-parse --short=8 HEAD 2>/dev/null || echo nogit)"
  if [ -n "$(git -C "$root" status --porcelain --untracked-files=no 2>/dev/null)" ]; then
    dirty="-$(git -C "$root" diff HEAD 2>/dev/null | cksum | cut -d' ' -f1)"
  fi
  echo "${sha}${dirty}-dev"
}

# require_kind_cluster KUBECONFIG NAME: refuse unless the kubeconfig points at a kind cluster
# on this machine: the API server is 127.0.0.1 or localhost, and the nodes include NAME's
# control plane node, named NAME-control-plane.
require_kind_cluster() {
  local kc="$1" name="$2" server host nodes
  server="$(KUBECONFIG="$kc" kubectl config view --minify -o 'jsonpath={.clusters[0].cluster.server}')"
  host="${server#*://}"; host="${host%%[:/]*}"
  case "$host" in
    127.0.0.1 | localhost) ;;
    *) die "refusing: the API server is ${server}, not 127.0.0.1 or localhost; this script only touches local kind clusters" ;;
  esac
  nodes="$(KUBECONFIG="$kc" kubectl get nodes -o 'jsonpath={.items[*].metadata.name}')"
  case " ${nodes} " in
    *" ${name}-control-plane "*) ;;
    *) die "refusing: no node named ${name}-control-plane (nodes: ${nodes:-none}); this is not the kind cluster ${name}" ;;
  esac
}

# show_rollout_failure KUBECONFIG NS DEPLOY CONTAINER: the pod's last events and a log tail.
show_rollout_failure() {
  local kc="$1" ns="$2" deploy="$3" container="$4"
  echo "dev-load: rollout failed; last events for ${deploy}:" >&2
  KUBECONFIG="$kc" kubectl -n "$ns" get events --sort-by=.lastTimestamp 2>&1 | grep -E "^LAST SEEN|${deploy}" | tail -n 15 >&2 || true
  # The newest pod of the deployment: the one the new image is in, not an old replica.
  local pod
  pod="$(KUBECONFIG="$kc" kubectl -n "$ns" get pods --sort-by=.metadata.creationTimestamp -o name 2>/dev/null | grep "/${deploy}-" | tail -n 1 || true)"
  [ -n "$pod" ] || { echo "dev-load: no pod of ${deploy} to read logs from" >&2; return 0; }
  echo "dev-load: log tail of ${container} in ${pod}:" >&2
  KUBECONFIG="$kc" kubectl -n "$ns" logs "$pod" -c "$container" --tail=30 >&2 2>&1 || true
}

main() {
  local component="" kind_name=kubemoot namespace=kubemoot timeout=3m
  while [ $# -gt 0 ]; do
    case "$1" in
      --kind-name) kind_name="${2:-}"; [ -n "$kind_name" ] || die "--kind-name needs a value"; shift 2 ;;
      --namespace) namespace="${2:-}"; [ -n "$namespace" ] || die "--namespace needs a value"; shift 2 ;;
      --timeout) timeout="${2:-}"; [ -n "$timeout" ] || die "--timeout needs a value"; shift 2 ;;
      -h | --help) usage; exit 0 ;;
      -*) usage; die "unknown option: $1" ;;
      *) [ -z "$component" ] || die "one component at a time, got ${component} and $1"; component="$1"; shift ;;
    esac
  done
  [ -n "$component" ] || { usage; exit 2; }

  # 1. The component's source and its place in the cluster.
  local row reason
  reason="$(lookup "$REFUSED" "$component")"
  [ -z "$reason" ] || die "${component} is ${reason}"
  row="$(lookup "$TABLE" "$component")"
  [ -n "$row" ] || { usage; die "unknown component: ${component}"; }
  local module pkg deploy container
  IFS='|' read -r module pkg deploy container <<<"$row"

  command -v ko >/dev/null 2>&1 || die "ko is not installed. Install it with: go install github.com/google/ko@${KO_VERSION}"
  local tool
  for tool in kind kubectl docker; do
    command -v "$tool" >/dev/null 2>&1 || die "${tool} is not installed or not on PATH"
  done

  local root
  root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

  # 4. A kubeconfig of our own, private, removed on exit.
  umask 077
  kc="$(mktemp "${TMPDIR:-/tmp}/dev-load-kubeconfig.XXXXXX")"
  trap 'rm -f "${kc:-}"' EXIT
  kind get kubeconfig --name "$kind_name" >"$kc" || die "kind has no cluster named ${kind_name} (kind get clusters lists them)"

  require_kind_cluster "$kc" "$kind_name"

  # 2. Build with ko into the local Docker daemon. --bare keeps the repository name as given.
  local tag image
  tag="$(image_tag "$root")"
  image="ko.local/kubemoot-${component}:${tag}"
  echo "dev-load: building ${image} from ${module} (${pkg})"
  (
    cd "${root}/${module}"
    KO_DOCKER_REPO="ko.local/kubemoot-${component}" KO_DEFAULTBASEIMAGE="$KO_BASE_IMAGE" \
      GOFLAGS="-buildvcs=false" \
      ko build --bare --local --tags "$tag" "$pkg" >/dev/null
  )

  # 3. Load it into every node of the kind cluster.
  kind load docker-image "$image" --name "$kind_name"

  # 5. Point the deployment at it. Imperative on purpose: see the header.
  KUBECONFIG="$kc" kubectl -n "$namespace" set image "deployment/${deploy}" "${container}=${image}"
  KUBECONFIG="$kc" kubectl -n "$namespace" patch "deployment/${deploy}" --type strategic \
    -p "{\"spec\":{\"template\":{\"spec\":{\"containers\":[{\"name\":\"${container}\",\"imagePullPolicy\":\"IfNotPresent\"}]}}}}"

  # 6. Wait on the rollout's state; --timeout is the safety net.
  local result=ok
  if ! KUBECONFIG="$kc" kubectl -n "$namespace" rollout status "deployment/${deploy}" --timeout="$timeout"; then
    result=failed
    show_rollout_failure "$kc" "$namespace" "$deploy" "$container"
  fi

  # 7. One line.
  echo "dev-load: ${component} ${image} rollout ${result}"
  [ "$result" = ok ]
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
