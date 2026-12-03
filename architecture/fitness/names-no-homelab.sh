#!/usr/bin/env bash
# Rule: names-no-homelab
# ADL: NEVER [names-no-homelab] what every install ships (the liaison, the operator chart templates and values, their docs) names a homelab or its hosts
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init names-no-homelab "${1:-}"
# The scan is the repository's own scripts/check-neutral-names.sh; this function runs it on the root.
if ! out="$("${ARCH_REPO}/scripts/check-neutral-names.sh" "${ROOT}" 2>&1)"; then
  arch_fail "$(tr '\n' ' ' <<<"${out}")"
fi
arch_done
