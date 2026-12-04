#!/usr/bin/env bash
# Rule: indexer-starts-as-provisioned-role
# ADL: ASSERT [indexer-starts-as-provisioned-role] the indexer's own start-up (its application.properties, its PgVectorStore bean and its JdbcTemplate) is tested in CI against a real PostgreSQL as the role the operator's provisioning makes (operator/cmd/vectorstore-provision), the store's schema is the namespace's schema, the JdbcTemplate does not run the CREATE SCHEMA and CREATE EXTENSION statements only the operator may, and no indexer test copies a statement of Spring AI's
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep over the indexer, the provisioning command and the vector store workflow.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init indexer-starts-as-provisioned-role "${1:-}"
# Engine: grep. Each piece of the rule is a file that must exist and say what it must say; a tree missing a piece fails.
test_file="$(find indexer/src/test -name 'PgVectorStoreStartupTest.java' 2>/dev/null | head -n 1)"
if [ -z "${test_file}" ]; then
  arch_fail "no PgVectorStoreStartupTest: the indexer's real start-up is not tested against PostgreSQL"
else
  for needle in '@SpringBootTest' 'LeastPrivilegeJdbcConfig' 'vectorStore.add' 'similaritySearch'; do
    grep -q "${needle}" "${test_file}" || arch_fail "${test_file} does not use ${needle}: it must start the real store, write a document and search it"
  done
fi
# No indexer test copies a statement of Spring AI's: the copy is what let the schema step go untested.
copied="$(grep -rnE 'CREATE[[:space:]]+(SCHEMA|EXTENSION|TABLE)' indexer/src/test 2>/dev/null | grep -vE '^[^:]+:[0-9]+:[[:space:]]*(//|\*)' || true)"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "an indexer test copies a Spring AI statement instead of running the real one: ${line}"
done <<<"${copied}"
# The provisioning command uses the operator's own Ensure, and the workflow runs the test with its login.
grep -q 'Ensure(' operator/cmd/vectorstore-provision/main.go 2>/dev/null ||
  arch_fail "operator/cmd/vectorstore-provision does not provision with the operator's Ensure"
wf=.github/workflows/ci-vectorstore.yaml
if ! grep -q 'vectorstore-provision' "${wf}" 2>/dev/null || ! grep -q 'PgVectorStoreStartupTest' "${wf}" 2>/dev/null; then
  arch_fail "${wf} does not run PgVectorStoreStartupTest with a login from vectorstore-provision"
fi
# The store's schema is the namespace's, and the JdbcTemplate skips what only the operator may run.
grep -q '^spring.ai.vectorstore.pgvector.schema-name=.*KUBEMOOT_VECTORSTORE_SCHEMA' indexer/src/main/resources/application.properties 2>/dev/null ||
  arch_fail "the indexer's pgvector schema-name is not the namespace's schema (KUBEMOOT_VECTORSTORE_SCHEMA)"
config="$(find indexer/src/main -name 'LeastPrivilegeJdbcConfig.java' 2>/dev/null | head -n 1)"
if [ -z "${config}" ] || ! grep -qE 'CREATE.*(EXTENSION|SCHEMA)|EXTENSION\|SCHEMA|SCHEMA\)' "${config}"; then
  arch_fail "the indexer has no JdbcTemplate that skips the CREATE SCHEMA and CREATE EXTENSION statements only the operator may run"
fi
arch_done
