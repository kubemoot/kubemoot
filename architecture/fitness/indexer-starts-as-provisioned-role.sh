#!/usr/bin/env bash
# Rule: indexer-starts-as-provisioned-role
# ADL: ASSERT [indexer-starts-as-provisioned-role] the indexer's own start-up (its application.properties, its PgVectorStore bean and its JdbcTemplate) is tested in CI against a real PostgreSQL as the role the operator's provisioning makes (operator/cmd/vectorstore-provision), the store's schema is the namespace's schema, the JdbcTemplate does not run the CREATE SCHEMA and CREATE EXTENSION statements only the operator may, and no indexer test stands in for the start-up by copying a statement of Spring AI's (the unit test of the skip itself, LeastPrivilegeJdbcConfigTest, whose subject is statement text, is the one exception)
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
copied="$(grep -rnE 'CREATE[[:space:]]+(SCHEMA|EXTENSION|TABLE)' indexer/src/test 2>/dev/null | grep -vE '^[^:]+:[0-9]+:[[:space:]]*(//|\*)' | grep -v 'LeastPrivilegeJdbcConfigTest.java' || true)"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "an indexer test copies a Spring AI statement instead of running the real one: ${line}"
done <<<"${copied}"
# The provisioning command uses the operator's own Ensure, and the workflow runs the test with its login.
grep -q 'Ensure(' operator/cmd/vectorstore-provision/main.go 2>/dev/null ||
  arch_fail "operator/cmd/vectorstore-provision does not provision with the operator's Ensure"
wf=.github/workflows/ci-vectorstore.yaml
for needle in 'vectorstore-provision' 'longTest' 'PgVectorStoreStartupTest' 'require-test-ran.sh'; do
  grep -q "${needle}" "${wf}" 2>/dev/null ||
    arch_fail "${wf} does not run PgVectorStoreStartupTest with a login from vectorstore-provision and fail when it did not run (${needle} is missing)"
done
# The store's schema is the namespace's, and the JdbcTemplate skips what only the operator may run.
grep -q '^spring.ai.vectorstore.pgvector.schema-name=.*KUBEMOOT_VECTORSTORE_SCHEMA' indexer/src/main/resources/application.properties 2>/dev/null ||
  arch_fail "the indexer's pgvector schema-name is not the namespace's schema (KUBEMOOT_VECTORSTORE_SCHEMA)"
config="$(find indexer/src/main -name 'LeastPrivilegeJdbcConfig.java' 2>/dev/null | head -n 1)"
# The skip is the anchored form: the whole statement is CREATE EXTENSION|SCHEMA IF NOT EXISTS <name>, so a looser
# pattern (a prefix match) that would skip a second statement riding along fails.
if [ -z "${config}" ] || ! grep -qE '"\^.*CREATE.*(EXTENSION|SCHEMA).*IF.*NOT.*EXISTS.*\$"' "${config}" || ! grep -q '\.matches()' "${config}"; then
  arch_fail "the indexer has no JdbcTemplate that skips exactly CREATE SCHEMA|EXTENSION IF NOT EXISTS <name> (an anchored, whole-statement pattern)"
fi
test_cfg="$(find indexer/src/test -name 'LeastPrivilegeJdbcConfigTest.java' 2>/dev/null | head -n 1)"
[ -n "${test_cfg}" ] || arch_fail "no LeastPrivilegeJdbcConfigTest: which statements are skipped and which are run is untested"
arch_done
