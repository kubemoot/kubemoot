#!/usr/bin/env bash
# Off adds prompt text.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
nats="${root}/agent-runtime/src/main/java/ai/kubemoot/agent/nats"
sed -i 's|return on ? claimsNote() : "";|return claimsNote();|' "${nats}/ClaimsReading.java"
