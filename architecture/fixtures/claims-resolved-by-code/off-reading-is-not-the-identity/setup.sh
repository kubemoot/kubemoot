#!/usr/bin/env bash
# Off no longer returns every text as sent.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
nats="${root}/agent-runtime/src/main/java/ai/kubemoot/agent/nats"
sed -i 's|if (!on) {|if (on) {|' "${nats}/ClaimsReading.java"
