#!/usr/bin/env bash
# The synthesis formats a message without the claims reading.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
nats="${root}/agent-runtime/src/main/java/ai/kubemoot/agent/nats"
sed -i 's|claimsOfThread.read(msg.agentName|msg.content + (msg.agentName|' "${nats}/DiscussionOrchestrator.java"
