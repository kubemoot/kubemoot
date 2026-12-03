#!/usr/bin/env bash
# Rule: versions-only-in-tags
# ADL: ASSERT [versions-only-in-tags] every Chart.yaml and package.json holds the version 0.0.0 (and appVersion 0.0.0 where a chart has one)
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init versions-only-in-tags "${1:-}"
while IFS= read -r f; do
  while IFS= read -r l; do
    v="$(sed -E 's/^(version|appVersion):[[:space:]]*//; s/[[:space:]]*#.*$//; s/^["'"'"']//; s/["'"'"']$//' <<<"${l}")"
    [ "${v}" = "0.0.0" ] || arch_fail "${f} holds ${l}, not 0.0.0 (a version lives in a git tag)"
  done < <(grep -E '^(version|appVersion):' "${f}")
done < <(find . -name Chart.yaml -not -path '*/node_modules/*' -not -path './architecture/*' -not -path '*/charts/*/charts/*' | sort)
while IFS= read -r f; do
  v="$(jq -r '.version // "0.0.0"' "${f}")"
  [ "${v}" = "0.0.0" ] || arch_fail "${f} holds version ${v}, not 0.0.0"
  lock="$(dirname "${f}")/package-lock.json"
  if [ -f "${lock}" ]; then
    lv="$(jq -r '.version // "0.0.0"' "${lock}")"
    pv="$(jq -r '.packages[""].version // "0.0.0"' "${lock}")"
    { [ "${lv}" = "0.0.0" ] && [ "${pv}" = "0.0.0" ]; } || arch_fail "${lock} holds the version ${lv} / ${pv}, not 0.0.0"
  fi
done < <(find . -name package.json -not -path '*/node_modules/*' -not -path './architecture/*' | sort)
arch_done
