#!/usr/bin/env bash
# A file the rule reads is missing, so nothing can be checked.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
nats="${root}/agent-runtime/src/main/java/ai/kubemoot/agent/nats"
rm "${nats}/ClaimsReading.java"
