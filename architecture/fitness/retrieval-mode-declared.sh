#!/usr/bin/env bash
# Rule: retrieval-mode-declared
# ADL: NEVER [retrieval-mode-declared] retrieval reaches an agent by any path but spec.ragSources or an enabled <source>_search tool: only the agent environment builder writes the runtime's rag-sources, and only RagClient reads them
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep and awk over the production-code, production-config and shell-scripts readers (the builder and RagClient anchors, the writers of KUBEMOOT_RAG_SOURCES_, the callers of ragSources()).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init retrieval-mode-declared "${1:-}"
builder=./operator/internal/controller/agent_env_rag.go
client=./agent-runtime/src/main/java/ai/kubemoot/agent/rag/RagClient.java
env_var='KUBEMOOT_RAG_SOURCES_'
stub_word='(^|[^a-z0-9])stub([^a-z0-9]|$)'

# lines_of <path> <evidence>: the evidence lines that belong to one file.
lines_of() {
  awk -v p="$1:" 'index($0, p) == 1' <<<"$2"
}

# report <case> <what> <lines>: one failure per non-empty line.
report() {
  local line
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "$1" "$2: ${line}"
  done <<<"$3"
}

# no-builder: the builder and RagClient exist, and the builder names spec.ragSources and the variables.
code=""
code="$(arch_read_production_code)" || code=""
for f in "${builder}" "${client}"; do
  [ -n "$(lines_of "${f}" "${code}")" ] || arch_fail no-builder "${f} is missing, so nothing can be checked"
done
built="$(lines_of "${builder}" "${code}")"
if [ -n "${built}" ]; then
  grep -qiE 'spec\.ragSources' <<<"${built}" ||
    arch_fail no-builder "${builder} does not name spec.ragSources, so it does not build the runtime's rag-sources from it"
  grep -qiE "${env_var}" <<<"${built}" ||
    arch_fail no-builder "${builder} does not name the ${env_var} variables, so it does not build the runtime's rag-sources"
fi

# test-harness (allowance of other-writer): a shell script in or below .github/scripts that names a stub on a non-comment line.
shell_stub="$(arch_read_shell_scripts "${stub_word}")" || shell_stub=""
harness="$(grep -E '^\./\.github/scripts/[^:]*\.(sh|bash):' <<<"${shell_stub}" | cut -d: -f1 | sort -u || true)"

# other-writer (with missing-source-kind): a file other than the builder names the variables, unless it is a test harness.
rc_sh=0
rc_cfg=0
rc_code=0
writes="$(arch_read_shell_scripts "${env_var}")" || rc_sh=1
cfg="$(arch_read_production_config "${env_var}")" || rc_cfg=1
prod="$(arch_read_production_code "${env_var}")" || rc_code=1
if [ $((rc_sh + rc_cfg + rc_code)) -eq 3 ]; then
  arch_fail other-writer "the tree holds no shell script, no production configuration and no production code, so nothing can be read"
fi
all="$(printf '%s\n%s\n%s\n' "${writes}" "${cfg}" "${prod}" | grep -v '^$' || true)"
while IFS= read -r line; do
  [ -n "${line}" ] || continue
  file="${line%%:*}"
  [ "${file}" = "${builder}" ] && continue
  if [ -n "${harness}" ] && grep -qxF -- "${file}" <<<"${harness}" && [[ "${file}" == ./.github/scripts/*.sh || "${file}" == ./.github/scripts/*.bash ]]; then
    continue
  fi
  arch_fail other-writer "a file other than the agent environment builder writes the runtime's rag-sources: ${line}"
done <<<"${all}"

# other-reader: production code of the agent runtime other than RagClient and AgentProperties calls ragSources().
calls="$(arch_read_production_code 'ragSources\(\)' | grep -E '^\./agent-runtime/' | grep -vE '/(RagClient|AgentProperties)\.java:' || true)"
report other-reader "the configured RAG sources are read outside RagClient and AgentProperties" "${calls}"
arch_done
