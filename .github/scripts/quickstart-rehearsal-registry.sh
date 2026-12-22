#!/usr/bin/env bash
# The registry of a Quickstart rehearsal. The released path of the Quickstart workflow pulls the
# chart and the images from a registry (ghcr.io/kubemoot after Publish Release publishes). The
# rehearsal runs the same steps against a release candidate, which lives in Harbor, and Harbor
# is reachable from the homelab runners only. kind needs Docker, which those runners do not
# have, so a homelab runner exports the candidate (export-quickstart-candidate.sh, as OCI
# layouts) and this script serves it from a throwaway registry on the hosted runner, at the
# same paths the release registry uses: REGISTRY/charts/kubemoot-operator and REGISTRY/NAME.
# An OCI layout keeps every digest, so a chart that pins an image by digest finds it.
#
# Usage:
#   quickstart-rehearsal-registry.sh serve DIR     serve DIR (chart.tgz, images.tsv, images/N) at REGISTRY
#   quickstart-rehearsal-registry.sh trust CLUSTER let the nodes of the kind cluster pull from REGISTRY over HTTP
#   quickstart-rehearsal-registry.sh stop          stop the registry
#
# Environment: REGISTRY, host:port/project on this machine, for example localhost:5001/kubemoot
# (required); STATE_DIR (default: ${RUNNER_TEMP:-/tmp}/rehearsal-registry) for the pid file;
# KIND_NETWORK (default kind). PUSH_WAIT_SECONDS (default 60) is a safety net for the registry
# to answer; the script goes on the moment it does.
# Sourced (by the tests), it defines the functions only. Tested by test-quickstart-rehearsal-registry.sh.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=/dev/null
source "${here}/quickstart-images.sh"

HOSTS_DIR=/etc/containerd/certs.d
STATE_DIR="${STATE_DIR:-${RUNNER_TEMP:-/tmp}/rehearsal-registry}"

die() { echo "quickstart-rehearsal-registry: $*" >&2; exit 1; }

# host_port: the host:port of REGISTRY.
host_port() { local r="${REGISTRY:?REGISTRY required}"; echo "${r%%/*}"; }

# target_ref REF: where the registry holds the image the chart names as REF. An image pinned only
# by digest has no tag to push to, so it gets one made from its digest; the digest still decides.
target_ref() {
  local ref="$1" name tag digest
  name="$(image_name "$ref")" tag="$(image_tag "$ref")" digest="$(image_digest "$ref")"
  [ -n "$tag" ] || tag="d-${digest#sha256:}"
  echo "${REGISTRY}/${name}:${tag:0:60}"
}

# wait_for_registry: return once the registry answers. Its answer is the state; the limit is a safety net.
wait_for_registry() {
  local i limit="${PUSH_WAIT_SECONDS:-60}"
  for ((i = 0; i < limit; i++)); do
    if curl -fsS "http://$(host_port)/v2/" >/dev/null 2>&1; then return 0; fi
    sleep 1
  done
  die "the registry at $(host_port) did not answer"
}

# push_image LAYOUT REF: push the layout, then check the registry holds the digest the chart pins.
push_image() {
  local layout="$1" ref="$2" target digest
  target="$(target_ref "$ref")"
  crane push "$layout" "$target" >/dev/null || die "cannot push ${layout} to ${target}"
  digest="$(image_digest "$ref")"
  if [ -n "$digest" ] && [ "$(crane digest "$target")" != "$digest" ]; then
    die "${target} does not hold ${digest}, which the chart pins"
  fi
}

serve() {
  local dir="${1:?usage: serve DIR}" layout ref port
  [ -f "${dir}/chart.tgz" ] && [ -f "${dir}/images.tsv" ] || die "${dir} holds no exported candidate (chart.tgz, images.tsv)"
  port="${REGISTRY%%/*}"
  port="${port##*:}"
  mkdir -p "$STATE_DIR"
  nohup crane registry serve --address "0.0.0.0:${port}" > "${STATE_DIR}/registry.log" 2>&1 &
  echo $! > "${STATE_DIR}/pid"
  wait_for_registry
  helm push "${dir}/chart.tgz" "oci://${REGISTRY}/charts" --plain-http >/dev/null || die "cannot push the chart to ${REGISTRY}"
  while IFS=$'\t' read -r layout ref; do
    push_image "${dir}/${layout}" "$ref"
  done < "${dir}/images.tsv"
  echo "serving the candidate at ${REGISTRY}"
}

# node_config HOST_PORT GATEWAY: the containerd hosts.toml that sends pulls of HOST_PORT to the
# registry on the runner, over HTTP.
node_config() {
  printf 'server = "http://%s"\n\n[host."http://%s"]\n  capabilities = ["pull", "resolve"]\n' "$1" "$2"
}

# node_gateway NODE: the IPv4 gateway of the node on the kind network, which is the runner. The node is asked, not
# the network: the network also lists its IPv6 range, in no fixed order and not always with a gateway.
node_gateway() {
  docker inspect "$1" --format "{{with index .NetworkSettings.Networks \"${KIND_NETWORK:-kind}\"}}{{.Gateway}}{{end}}"
}

# trust CLUSTER: the kind nodes resolve the registry's name to themselves, so each is told to pull it from
# the runner (the gateway of the kind network) over HTTP.
trust() {
  local cluster="${1:?usage: trust CLUSTER}" hp node gateway
  hp="$(host_port)"
  for node in $(kind get nodes --name "$cluster"); do
    gateway="$(node_gateway "$node")"
    [ -n "$gateway" ] || die "${node} has no IPv4 gateway on the ${KIND_NETWORK:-kind} network"
    docker exec "$node" mkdir -p "${HOSTS_DIR}/${hp}"
    node_config "$hp" "${gateway}:${hp##*:}" | docker exec -i "$node" tee "${HOSTS_DIR}/${hp}/hosts.toml" >/dev/null
  done
}

stop() {
  [ ! -f "${STATE_DIR}/pid" ] || kill "$(cat "${STATE_DIR}/pid")" 2>/dev/null || true
  rm -f "${STATE_DIR}/pid"
}

main() {
  case "${1:-}" in
    serve) serve "${2:-}" ;;
    trust) trust "${2:-}" ;;
    stop) stop ;;
    *) echo "usage: quickstart-rehearsal-registry.sh serve DIR|trust CLUSTER|stop" >&2; return 64 ;;
  esac
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
