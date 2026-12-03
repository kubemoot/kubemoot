#!/usr/bin/env bash
# Rule: bus-bind-never-create
# ADL: ASSERT [bus-bind-never-create] components bind to streams and buckets and never create them: only the operator's provisioning, the Moot store's unbound mode and test helpers do
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init bus-bind-never-create "${1:-}"
# Allowed: the operator's provisioning (natsaccounts and its own bus client), the Moot store's unbound
# mode (the deployed store is bound), and the sidecar's test helper.
allowed='^\./(operator/pkg/natsaccounts|operator/internal/nats|moot-store/internal/natsstore|agent-sidecar/internal/bustest)/'
hits="$(arch_scan '\.(CreateKeyValue|CreateOrUpdateKeyValue|UpdateKeyValue|CreateStream|CreateOrUpdateStream|UpdateStream|AddStream|CreateObjectStore|CreateOrUpdateObjectStore)\(' "${allowed}" drop '*.go')"
hits+=$'\n'"$(arch_scan '\.(addStream|updateStream|createKeyValue|createObjectStore)\(' "${allowed}" drop '*.java')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "creates a stream or bucket instead of binding to the operator's: ${line}"
done <<<"${hits}"
arch_done
