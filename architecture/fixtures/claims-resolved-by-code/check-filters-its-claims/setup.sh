#!/usr/bin/env bash
# An unresolved claim is dropped, not marked.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
nats="${root}/agent-runtime/src/main/java/ai/kubemoot/agent/nats"
sed -i 's|for (String ref : refs) {|for (String ref : refs.stream().filter(r -> !r.isBlank()).toList()) {|' "${nats}/SourcedClaims.java"
