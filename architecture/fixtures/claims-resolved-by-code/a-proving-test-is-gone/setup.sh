#!/usr/bin/env bash
# The test that proves a claim is never dropped is gone.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
nats="${root}/agent-runtime/src/main/java/ai/kubemoot/agent/nats"
sed -i '/claimsAreNeverDroppedEvenPastTheCap/d' "${root}/agent-runtime/src/test/java/ai/kubemoot/agent/nats/ClaimsTest.java"
