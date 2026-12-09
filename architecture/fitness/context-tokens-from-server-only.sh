#!/usr/bin/env bash
# Rule: context-tokens-from-server-only
# ADL: NEVER [context-tokens-from-server-only] an agent's prompt token figure is estimated: the agent-runtime's context package records prompt tokens only from the count a model server returned with a call (ContextMeter.promptTokens takes that count and nothing else), and neither that package nor the operator's crew_context.go uses a tokenizer, a characters-per-token ratio or any estimate, so the Crew status names only what an agent observed and an agent that reported nothing has no context in it
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init context-tokens-from-server-only "${1:-}"
meter_dir="agent-runtime/src/main/java/ai/kubemoot/agent/context"
status_file="operator/internal/controller/crew_context.go"
# The rule names two places; a tree without them cannot be checked, so it never passes vacuously.
[ -d "${meter_dir}" ] || arch_fail "${meter_dir} is missing, so nothing can be checked"
[ -f "${status_file}" ] || arch_fail "${status_file} is missing, so nothing can be checked"
# An estimate of tokens: a tokenizer, a characters-per-token ratio, a division of characters by a small constant.
hits="$(arch_scan '[Tt]okeni[sz]er|CharsPerToken|TokenDensity|[Ee]stimat|[Cc]har[a-zA-Z]*[[:space:]]*/[[:space:]]*[0-9]+|length\(\)[[:space:]]*/[[:space:]]*[0-9]+' \
  '' drop '*.go' '*.java' | grep -E '^\./(agent-runtime/src/main/java/ai/kubemoot/agent/context/|operator/internal/controller/crew_context\.go)' || true)"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "estimates tokens instead of taking the server's count: ${line}"
done <<<"${hits}"
# The meter takes the server's count: promptTokens(String model, Integer tokens), and no other way in.
if [ -f "${meter_dir}/ContextMeter.java" ]; then
  grep -q 'public void promptTokens(String model, Integer tokens)' "${meter_dir}/ContextMeter.java" ||
    arch_fail "ContextMeter.promptTokens no longer takes the model server's count"
  [ "$(grep -c 'public void [a-zA-Z]*[Tt]oken' "${meter_dir}/ContextMeter.java")" -le 1 ] ||
    arch_fail "ContextMeter has a second way to record tokens besides promptTokens"
fi
arch_done
