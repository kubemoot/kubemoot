#!/usr/bin/env bash
# A key is no longer checked against what the agent produced.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
nats="${root}/agent-runtime/src/main/java/ai/kubemoot/agent/nats"
sed -i 's|sources.producedKey(agent, ref)|true|' "${nats}/SourcedClaims.java"
