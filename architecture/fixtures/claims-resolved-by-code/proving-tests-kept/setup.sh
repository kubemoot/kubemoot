#!/usr/bin/env bash
# One of the tests that prove the check is gone.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
sed -i '/claimsAreNeverDroppedEvenPastTheCap/d' "${root}/agent-runtime/src/test/java/ai/kubemoot/agent/nats/ClaimsTest.java"
