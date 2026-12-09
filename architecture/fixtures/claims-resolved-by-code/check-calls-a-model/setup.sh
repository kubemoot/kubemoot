#!/usr/bin/env bash
# A claim checked by asking a model is not deterministic.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
nats="${root}/agent-runtime/src/main/java/ai/kubemoot/agent/nats"
sed -i 's|^final class SourcedClaims {|final class SourcedClaims {\n    private ai.kubemoot.agent.chat.ChatService chatService;|' "${nats}/SourcedClaims.java"
