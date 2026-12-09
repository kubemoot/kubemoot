#!/usr/bin/env bash
# The coordinator builds its own claims reading instead of the shared wiring: two paths can drift.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
nats="${root}/agent-runtime/src/main/java/ai/kubemoot/agent/nats"
printf 'package ai.kubemoot.agent.nats;\nfinal class Own {\n    Object r() { return ClaimsReading.fromConfig(null, null, null); }\n}\n' > "${nats}/Own.java"
