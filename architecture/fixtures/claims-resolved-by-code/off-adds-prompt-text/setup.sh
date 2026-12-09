#!/usr/bin/env bash
# Off adds prompt text.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
nats="${root}/agent-runtime/src/main/java/ai/kubemoot/agent/nats"
sed -i 's|return on ? PROMPT_NOTE : "";|return PROMPT_NOTE;|' "${nats}/ClaimsReading.java"
