#!/usr/bin/env bash
# Rule: retrieval-contract-only
# ADL: NEVER [retrieval-contract-only] the agent runtime reaches retrieval through anything but the MCP tool contract: it imports no JDBC, PostgreSQL or vector database client and opens no database connection
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: a small script (grep). Production code and the Gradle build file only; tests and docs never count.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init retrieval-contract-only "${1:-}"
# A source scan of the agent runtime's production code and build file: nothing there speaks to a database.
# A runtime with no source tree has nothing to check, which is a failure, never a pass.
runtime=agent-runtime
if [ ! -d "${runtime}/src/main" ]; then
  arch_fail "${runtime}/src/main does not exist, so nothing can be checked"
else
  hits="$(grep -rInE --include='*.java' --include='*.kts' --include='*.properties' \
    -e '(import|from)[[:space:]]+(java\.sql|javax\.sql|org\.postgresql|io\.qdrant|io\.milvus|org\.springframework\.(jdbc|ai\.vectorstore))' \
    -e 'jdbc:|DriverManager|DataSource|pgvector|qdrant|milvus|chromadb|weaviate' \
    -e 'postgresql|spring-ai|quarkus-jdbc|agroal' \
    "${runtime}/build.gradle.kts" "${runtime}/src/main" 2>/dev/null |
    grep -vE '^[^:]+:[0-9]+:[[:space:]]*(//|#|\*|/\*)' || true)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "the agent runtime reaches a store itself, not through the contract: ${line}"
  done <<<"${hits}"
fi
arch_done
