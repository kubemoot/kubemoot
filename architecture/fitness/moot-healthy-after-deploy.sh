#!/usr/bin/env bash
# Rule: moot-healthy-after-deploy
# ADL: ASSERT [moot-healthy-after-deploy] after every deploy reconciles, every Moot reports Ready, Store and Bus True, its store Deployment is available, and its store Service has a ready endpoint, the address its crews' agents call
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Tier: runtime. Engine: kubectl and jq (lib/moot-health.jq). With no argument it reads the cluster the
# current kubectl context points at; with a directory it reads the recording there (moots.json, deployments.json, endpointslices.json), which is how the
# violation fixtures run offline.
# Recordings: moots.json deployments.json endpointslices.json
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
# A recording directory is made absolute before arch_init changes into the repository.
src="${1:-}"
[ -z "${src}" ] || src="$(cd "${src}" 2>/dev/null && pwd)" || src="/nonexistent-recording-dir"
arch_init moot-healthy-after-deploy ""
jq_file="${ARCH_DIR}/fitness/lib/moot-health.jq"
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT
if [ -n "${src}" ]; then
  [ -d "${src}" ] || { arch_fail "${1} is not a directory of recordings"; arch_done; }
  for f in moots deployments endpointslices; do
    if [ -s "${src}/${f}.json" ]; then cp "${src}/${f}.json" "${work}/${f}.json"
    else arch_fail "${src}/${f}.json is missing or empty, so nothing can be checked"; fi
  done
else
  kubectl get moots -A -o json >"${work}/moots.json" || arch_fail "kubectl could not list Moots"
  kubectl get deployments -A -l app.kubernetes.io/name=moot-store -o json >"${work}/deployments.json" || arch_fail "kubectl could not list store Deployments"
  kubectl get endpointslices -A -l kubernetes.io/service-name=moot-store -o json >"${work}/endpointslices.json" || arch_fail "kubectl could not list store EndpointSlices"
fi
if [ "${FAILURES}" -eq 0 ]; then
  bad="$(jq -nr --slurpfile moots "${work}/moots.json" --slurpfile deployments "${work}/deployments.json" \
    --slurpfile slices "${work}/endpointslices.json" -f "${jq_file}")" || arch_fail "the recordings are not readable JSON (jq said the above)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "${line}"
  done <<<"${bad:-}"
fi
arch_done
