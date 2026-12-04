#!/usr/bin/env bash
# Rule: retrieval-store-role-confined
# ADL: NEVER [retrieval-store-role-confined] a namespace's vector store role is granted CREATE on the database, or SUPERUSER, CREATEDB or CREATEROLE, or any production code of the retrieval components but the operator's provisioning (operator/internal/vectorstore) creates an extension: the operator alone creates the extensions the store's clients need; the exemptions are moot-store, which has its own database and migration that creates vector, and query-service-go/cmd/qs-conformance-fixture, a test fixture that makes its own database
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep over the operator's provisioning code and the other production sources.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init retrieval-store-role-confined "${1:-}"
# Engine: grep. The provisioning code is the non-test Go of operator/internal/vectorstore; a tree without it fails.
dir=operator/internal/vectorstore
files="$(find "${dir}" -maxdepth 1 -name '*.go' ! -name '*_test.go' 2>/dev/null | sort)"
if [ -z "${files}" ]; then
  arch_fail "${dir} holds no provisioning code, so the role's privileges cannot be checked"
else
  # The role is made with every dangerous flag switched off, spelled out.
  for flag in NOSUPERUSER NOCREATEDB NOCREATEROLE; do
    # shellcheck disable=SC2086
    grep -q "${flag}" ${files} || arch_fail "the role is not made with ${flag}"
  done
  # A flag that switches a privilege on: SUPERUSER, CREATEDB or CREATEROLE not preceded by NO.
  # shellcheck disable=SC2086
  while IFS= read -r l; do
    [ -n "${l}" ] && arch_fail "the role is given a privilege it must not hold: ${l}"
  done < <(grep -nE '(^|[^A-Za-z])(SUPERUSER|CREATEDB|CREATEROLE)' ${files} | grep -vE '^[^:]+:[0-9]+:[[:space:]]*//' || true)
  # shellcheck disable=SC2086
  while IFS= read -r l; do
    [ -n "${l}" ] && arch_fail "the role is granted CREATE on the database: ${l}"
  done < <(grep -nEi 'GRANT[^;"]*(CREATE|ALL)[^;"]* ON DATABASE' ${files} | grep -vE '^[^:]+:[0-9]+:[[:space:]]*//' || true)
fi
# The operator alone creates extensions: no other production source of the retrieval components runs CREATE EXTENSION.
# The exemptions named in the rule: moot-store (its own database and migration) and the conformance fixture (its own database).
hits="$(arch_scan 'CREATE[[:space:]]+EXTENSION' '^\./(moot-store|operator/internal/vectorstore|query-service-go/cmd/qs-conformance-fixture)/' drop '*.go' '*.java' '*.py' '*.sql' '*.sh' '*.yaml' '*.properties')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "creates an extension outside the operator's provisioning: ${line}"
done <<<"${hits}"
arch_done
