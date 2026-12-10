#!/usr/bin/env bash
# Tests for assemble-multiarch-image.sh and for publishing its result, with the real crane
# against throwaway in-memory registries (`crane registry serve`) standing in for Harbor, the
# base registry and the release registry. Nothing is pulled from a real registry and
# nothing runs the arm64 binary (the fixtures are text files).
#
# The index case of the release: publish-release-image.sh copies the index by digest, so the
# release registry holds the same index digest with both platforms, and the arm64 image
# keeps its process and labels.
# Usage: bash .github/scripts/test-assemble-multiarch-image.sh   (exit 0 = all passed)
# shellcheck disable=SC2154 # REG_<name> are set by start_registry
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
# crane is installed in CI (ci-release-scripts.yaml); a dev host without it skips, CI never does.
if ! command -v crane >/dev/null 2>&1; then
  if [ "${CI:-}" = true ]; then echo "crane is required in CI (.github/scripts/install-crane.sh)"; exit 1; fi
  echo "crane not found: skipping the multi-arch assembly test; CI runs it"
  exit 0
fi
command -v jq >/dev/null 2>&1 || { echo "jq is required"; exit 1; }

failures=0
check() {
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi
}

work="$(mktemp -d)"
pids=()
cleanup() {
  [ "${#pids[@]}" -eq 0 ] || kill "${pids[@]}" 2>/dev/null || true
  rm -rf "$work"
}
trap cleanup EXIT
export HOME="${work}/home" DOCKER_CONFIG="${work}/home/.docker"
mkdir -p "$DOCKER_CONFIG"

# free_port: a port nothing listens on now (the registry binds it right after).
free_port() {
  python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'
}

# start_registry NAME: serve an in-memory registry on a free port and wait until it answers
# /v2/ (state, not time; the 20 s deadline is a safety net). Sets REG_<NAME> to host:port.
# A process that exits early stops the test at once with its log; a port taken in the gap
# between free_port and the bind is retried on another port.
start_registry() {
  local log="${work}/$1.log" port pid tries ready
  for tries in 1 2 3; do
    port="$(free_port)"
    crane registry serve --address "127.0.0.1:${port}" >"$log" 2>&1 &
    pid=$!
    pids+=("$pid")
    ready=false
    for _ in $(seq 1 200); do
      if ! kill -0 "$pid" 2>/dev/null; then break; fi
      if curl -fsS "http://127.0.0.1:${port}/v2/" >/dev/null 2>&1; then ready=true; break; fi
      sleep 0.1
    done
    if [ "$ready" = true ]; then
      printf -v "REG_$1" '%s' "127.0.0.1:${port}"
      return 0
    fi
    echo "registry $1 attempt ${tries} on port ${port} failed:"; cat "$log"
    kill "$pid" 2>/dev/null || true
  done
  echo "registry $1 did not start"
  exit 1
}
start_registry harbor
start_registry base
start_registry release

# A run image index with an amd64 and an arm64 image, as run-static is.
tar_of() { mkdir -p "${work}/t/$1" && echo "$1" > "${work}/t/$1/file" && tar -C "${work}/t" -cf "${work}/$1.tar" "$1"; }
tar_of baselayer
for arch in amd64 arm64; do
  crane append --oci-empty-base -f "${work}/baselayer.tar" -t "${REG_base}/run-static:${arch}" >/dev/null 2>&1
  crane mutate "${REG_base}/run-static:${arch}" --set-platform "linux/${arch}" -u 1002:1001 \
    -l io.buildpacks.stack.id=io.buildpacks.stacks.noble.static -t "${REG_base}/run-static:${arch}" >/dev/null 2>&1
done
crane index append -t "${REG_base}/run-static:0.0.1" \
  -m "${REG_base}/run-static:amd64" -m "${REG_base}/run-static:arm64" >/dev/null 2>&1
base="${REG_base}/run-static:0.0.1@$(crane digest "${REG_base}/run-static:0.0.1")"

# The amd64 image the Paketo build pushes to :<sha>: one image with OCI labels.
sha=0123456789abcdef0123456789abcdef01234567
img="${REG_harbor}/kubemoot/mcp-bridge"
echo "amd64 binary" > "${work}/bridge"
echo "arm64 binary" > "${work}/bridge.arm64"
mkdir -p "${work}/l/workspace" && cp "${work}/bridge" "${work}/l/workspace/bridge"
tar -C "${work}/l" -cf "${work}/amd.tar" workspace
crane append -b "${REG_base}/run-static:amd64" -f "${work}/amd.tar" -t "${img}:${sha}" >/dev/null 2>&1
crane mutate "${img}:${sha}" -e CNB_PROCESS=web \
  -l org.opencontainers.image.source=https://github.com/kubemoot/kubemoot \
  -l org.opencontainers.image.licenses=Apache-2.0 -l "org.opencontainers.image.revision=${sha}" \
  -l io.buildpacks.project.metadata=x -t "${img}:${sha}" >/dev/null 2>&1
amd_digest="$(crane digest "${img}:${sha}")"

assemble() { bash "${here}/assemble-multiarch-image.sh" "$@"; }

# Unexpected inputs fail before anything is pushed.
status() { if "$@" >/dev/null 2>&1; then echo 0; else echo $?; fi; }
check "refuses a short SHA" 2 "$(status assemble "$img" abc bridge "${work}/bridge.arm64" "$base")"
check "refuses a base that is not pinned by digest" 2 "$(status assemble "$img" "$sha" bridge "${work}/bridge.arm64" "${REG_base}/run-static:0.0.1")"
check "refuses a missing arm64 binary" 2 "$(status assemble "$img" "$sha" bridge "${work}/none" "$base")"
check "refuses a binary name with a path" 2 "$(status assemble "$img" "$sha" ../bridge "${work}/bridge.arm64" "$base")"
check "refuses a missing amd64 image" 2 "$(status assemble "$img" ffffffffffffffffffffffffffffffffffffffff bridge "${work}/bridge.arm64" "$base")"
check "pushed nothing on refusal" "$amd_digest" "$(crane digest "${img}:${sha}")"

assemble "$img" "$sha" bridge "${work}/bridge.arm64" "$base" >/dev/null 2>&1 && st=0 || st=$?
check "assembles the index" 0 "$st"
index_digest="$(crane digest "${img}:${sha}")"
manifest="$(crane manifest "${img}:${sha}")"
check "the tag now holds an index" "application/vnd.oci.image.index.v1+json" "$(jq -r .mediaType <<<"$manifest")"
check "the index has amd64 and arm64, in that order" "linux/amd64 linux/arm64" \
  "$(jq -r '[.manifests[].platform | "\(.os)/\(.architecture)"] | join(" ")' <<<"$manifest")"
check "the amd64 image is the one Paketo built, unchanged" "$amd_digest" "$(jq -r '.manifests[0].digest' <<<"$manifest")"
arm="${img}@$(jq -r '.manifests[1].digest' <<<"$manifest")"
cfg="$(crane config "$arm")"
check "the arm64 image is arm64 linux" "arm64 linux" "$(jq -r '"\(.architecture) \(.os)"' <<<"$cfg")"
check "starts the binary directly" '["/workspace/bridge"]' "$(jq -c .config.Entrypoint <<<"$cfg")"
check "runs from /workspace as the run image's user" "/workspace 1002:1001" "$(jq -r '"\(.config.WorkingDir) \(.config.User)"' <<<"$cfg")"
check "carries the OCI labels of the amd64 image" \
  "Apache-2.0 ${sha} https://github.com/kubemoot/kubemoot" \
  "$(jq -r '.config.Labels | "\(.["org.opencontainers.image.licenses"]) \(.["org.opencontainers.image.revision"]) \(.["org.opencontainers.image.source"])"' <<<"$cfg")"
check "keeps the run image's own labels" io.buildpacks.stacks.noble.static \
  "$(jq -r '.config.Labels["io.buildpacks.stack.id"]' <<<"$cfg")"
check "does not copy the buildpacks project metadata" null "$(jq -r '.config.Labels["io.buildpacks.project.metadata"]' <<<"$cfg")"
rm -rf "${work}/x" && mkdir "${work}/x" && crane export "$arm" - | tar -xf - -C "${work}/x"
check "the layer holds the arm64 binary at /workspace/bridge" "arm64 binary" "$(cat "${work}/x/workspace/bridge")"
check "the binary is executable" 755 "$(stat -c %a "${work}/x/workspace/bridge")"

# A rerun finds the index and leaves it alone.
assemble "$img" "$sha" bridge "${work}/bridge.arm64" "$base" >/dev/null 2>&1 && st=0 || st=$?
check "a rerun succeeds" 0 "$st"
check "a rerun leaves the index as it is" "$index_digest" "$(crane digest "${img}:${sha}")"

# The release path: the retag copies the tag in Harbor, publish-release-image.sh copies it by
# digest to the release registry. Both keep the index.
retag_version=0.12.3-rc.4
bash "${here}/retag-image.sh" "$img" "$sha" "$retag_version" >/dev/null 2>&1 && st=0 || st=$?
check "the retag copies the index" 0 "$st"
check "the candidate tag is the index digest" "$index_digest" "$(crane digest --insecure "${img}:${retag_version}")"
RELEASE_REGISTRY="${REG_release}/kubemoot" GHCR_USERNAME=u GHCR_TOKEN=t HARBOR_USERNAME=u HARBOR_PASSWORD=p \
  bash "${here}/publish-release-image.sh" "${img}@${index_digest}" 0.12.3 >/dev/null 2>&1 && st=0 || st=$?
check "publishes the index by digest" 0 "$st"
check "the release registry holds the same index digest" "$index_digest" "$(crane digest "${REG_release}/kubemoot/mcp-bridge:0.12.3")"
check "and both platforms" "linux/amd64 linux/arm64" \
  "$(crane manifest "${REG_release}/kubemoot/mcp-bridge:0.12.3" | jq -r '[.manifests[].platform | "\(.os)/\(.architecture)"] | join(" ")')"
check "the arm64 image is pullable from the release registry" "arm64 binary" \
  "$(rm -rf "${work}/y" && mkdir "${work}/y" && crane export --platform linux/arm64 "${REG_release}/kubemoot/mcp-bridge:0.12.3" - | tar -xf - -C "${work}/y" && cat "${work}/y/workspace/bridge")"

if [ "$failures" -gt 0 ]; then
  echo "${failures} test(s) failed"
  exit 1
fi
echo "all assemble-multiarch-image tests passed"
