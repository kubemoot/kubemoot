#!/usr/bin/env bash
# A review reads the thread without the claims reading.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
nats="${root}/agent-runtime/src/main/java/ai/kubemoot/agent/nats"
sed -i 's|claimsWiring.reading().of(|reader().of(|' "${nats}/DiscussionSubscriber.java"
