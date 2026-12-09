#!/usr/bin/env bash
# The reading no longer goes through the one check.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
nats="${root}/agent-runtime/src/main/java/ai/kubemoot/agent/nats"
sed -i 's|SourcedClaims.read(|SourcedClaims.skip(|' "${nats}/ClaimsReading.java"
