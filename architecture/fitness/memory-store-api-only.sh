#!/usr/bin/env bash
# Rule: memory-store-api-only
# ADL: NEVER [memory-store-api-only] a component outside moot-store imports a store backend or names a memory bucket (the operator packages that make the assets and write the store's grants, bus, natsaccounts and mesh, are the one stated exception)
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init memory-store-api-only "${1:-}"
# The operator packages bus, natsaccounts and mesh make the store's assets (buckets and streams) and so name them;
# the store itself is the other owner. Nothing else may.
hits="$(arch_scan 'moot-store/internal/(natsstore|pgstore)|bus\.MootStore(Prefix|Name|KVKinds|Stream|CrewKeyPrefix)|mootstore_' \
  '^\./(moot-store|operator/pkg/bus|operator/pkg/mesh|operator/pkg/natsaccounts)/' keep '*.go' '*.java' '*.ts' '*.svelte')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "reaches memory outside the Moot store's API: ${line}"
done <<<"${hits}"
arch_done
