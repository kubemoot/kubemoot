#!/usr/bin/env bash
# Rule: moot-healthy-after-deploy
# ADL: ASSERT [moot-healthy-after-deploy] after every deploy reconciles, every Moot is healthy and its crews can reach their store
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Tier: runtime. Engine: arch_read_cluster (kubectl) and jq (lib/moot-health.jq). With no argument it reads the cluster the
# current kubectl context points at; with a directory it reads the recording there (moots.json, deployments.json and endpointslices.json), which is how the
# violation fixtures run offline.
# Recordings: moots.json deployments.json endpointslices.json
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
# A recording directory is made absolute before arch_init changes into the repository.
src="${1:-}"
[ -z "${src}" ] || src="$(cd "${src}" 2>/dev/null && pwd)" || src="/nonexistent-recording-dir"
arch_init moot-healthy-after-deploy ""
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT

# moot-healthy-after-deploy/unreadable: a list that is missing, empty or not JSON means nothing was checked, and no other case is judged.
load() { # <name> [kubectl get arguments]: the list into ${work}/<name>.json
  local name="$1"
  shift
  arch_read_cluster "${src}" "${name}" "${name}" "$@" >"${work}/${name}.json" ||
    arch_fail unreadable "the ${name} list is missing, empty or not JSON in ${src:-the cluster}, so nothing can be checked"
}
load moots
load deployments -A
load endpointslices -A

# classify <line>: the case of one line of lib/moot-health.jq.
classify() {
  case "$1" in
    "no Moot found"*) echo no-moots ;;
    *": condition "*) echo condition-not-true ;;
    *"does not exist") echo store-missing ;;
    *"is not available"*) echo store-not-available ;;
    *"no ready endpoint"*) echo store-unreachable ;;
    *) echo "" ;;
  esac
}

# moot-healthy-after-deploy/condition-not-true, store-missing, store-not-available, store-unreachable and no-moots.
# An endpoint that has no ready field is ready (moot-healthy-after-deploy/endpoint-without-ready), as the jq file reads it.
if [ "${FAILURES}" -eq 0 ]; then
  bad="$(jq -nr --slurpfile moots "${work}/moots.json" \
    --slurpfile deployments "${work}/deployments.json" \
    --slurpfile slices "${work}/endpointslices.json" \
    -f "${ARCH_DIR}/fitness/lib/moot-health.jq")" || arch_fail unreadable "the recordings are not readable JSON (jq said the above)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "$(classify "${line}")" "${line}"
  done <<<"${bad:-}"
fi
arch_done
