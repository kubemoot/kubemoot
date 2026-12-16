#!/usr/bin/env bash
# Rule: peers-off-unless-listed
# ADL: NEVER [peers-off-unless-listed] a crew calls another crew when the Moot's policy has peers off or does not list the pair of crews
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code and arch_read_production_config over the peer policy, the Moot CRD and the door, judged by awk, grep and yq.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init peers-off-unless-listed "${1:-}"
code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# file_text <path>: the production lines of one file with the path and line number cut off.
file_text() { grep -F "./$1:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true; }

# door_text: the production lines of every peers file of the door, with the path and line number cut off.
door_text() { grep -E '^\./discussion-gateway/internal/api/peers[a-z_]*\.go:' <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true; }

# body_of <text> <func-regex>: the lines of the functions whose declaration matches, up to the next function.
body_of() { RE="$2" awk '/^func / { on = ($0 ~ ENVIRON["RE"]) } on { print }' <<<"$1"; }

# has <pattern> <text>: succeeds when a line of the text matches the extended pattern (counted, never piped into a quiet grep).
has() { [ "$(grep -cE "$1" <<<"$2" || true)" -gt 0 ]; }

policy_path='operator/pkg/peerpolicy/peerpolicy.go'
crd_path='operator/config/crd/bases/kubemoot.ai_moots.yaml'
door_path='discussion-gateway/internal/api/peers.go'
policy="$(file_text "${policy_path}")"

# peers-off-unless-listed/nothing-read: with no peer policy in the tree nothing was checked, and the other cases are not judged.
if [ -z "${policy}" ]; then
  arch_fail nothing-read "the tree holds no ${policy_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# peers-off-unless-listed/default-on: the Default function sets Enabled to true, or the CRD defaults spec.peers.enabled to true.
hit="$(body_of "${policy}" '^func Default\(' | grep -E 'Enabled:[[:space:]]*true' | head -n 1 || true)"
if [ -n "${hit}" ]; then
  arch_fail default-on "the Default of the peer policy turns peer calls on: ${hit}"
fi
crd="$(arch_read_production_config 2>/dev/null | grep -F "./${crd_path}:" | sed -E 's/^[^:]+:[0-9]+://' || true)"
if [ -n "${crd}" ]; then
  crd_file="$(mktemp)"
  printf '%s\n' "${crd}" >"${crd_file}"
  value="$(yq -r '[.spec.versions[].schema.openAPIV3Schema.properties.spec.properties.peers.properties.enabled.default] | map(select(. == true)) | length' "${crd_file}" 2>/dev/null || echo 0)"
  rm -f "${crd_file}"
  if [ "${value}" != "0" ]; then
    arch_fail default-on "${crd_path} defaults spec.peers.enabled to true"
  fi
fi

# peers-off-unless-listed/pair-test-skipped: the door asks the policy about the pair, and the policy's Allows reads Enabled.
door="$(door_text)"
if ! has '\.Allows\(' "${door}"; then
  arch_fail pair-test-skipped "${door_path} never asks the policy whether it allows the pair"
fi
if ! has '\.Enabled\b' "$(body_of "${policy}" 'Allows\(')"; then
  arch_fail pair-test-skipped "the Allows of ${policy_path} answers without reading Enabled"
fi
arch_done
