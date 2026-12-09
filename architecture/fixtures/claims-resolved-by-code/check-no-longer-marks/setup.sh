#!/usr/bin/env bash
# The unsupported mark is gone.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
nats="${root}/agent-runtime/src/main/java/ai/kubemoot/agent/nats"
sed -i 's|UNSUPPORTED|REMOVED|g' "${nats}/SourcedClaims.java"
