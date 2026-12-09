#!/usr/bin/env bash
# A second production reader of evidence reads claims unchecked.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
nats="${root}/agent-runtime/src/main/java/ai/kubemoot/agent/nats"
printf 'package ai.kubemoot.agent.nats;\nfinal class Other {\n    Object x(com.fasterxml.jackson.databind.JsonNode m) { return m.path("evidence"); }\n}\n' > "${nats}/Other.java"
