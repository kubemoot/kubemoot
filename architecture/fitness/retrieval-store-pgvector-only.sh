#!/usr/bin/env bash
# Rule: retrieval-store-pgvector-only
# ADL: NEVER [retrieval-store-pgvector-only] a dependency file or an import names a vector database other than pgvector: qdrant, milvus, chroma or weaviate
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep over the dependency files and the production imports.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init retrieval-store-pgvector-only "${1:-}"
# Engine: grep. The dependency files of every component and the import lines of production code; a store
# named in docs, tests or comments never counts. A tree with no dependency file has nothing to check, which is a failure.
stores='qdrant|milvus|chroma|weaviate'
deps="$(find . \( -name node_modules -o -name .git -o -path ./architecture \) -prune -o -type f \
  \( -name go.mod -o -name build.gradle.kts -o -name 'requirements*.txt' -o -name 'requirements*.in' -o -name package.json \
     -o -name pom.xml -o -name pyproject.toml \) -print | sort)"
if [ -z "${deps}" ]; then
  arch_fail "no go.mod, Gradle, requirements or package.json file found, so nothing can be checked"
else
  while IFS= read -r f; do
    while IFS= read -r hit; do
      [ -n "${hit}" ] && arch_fail "${f} depends on a vector database other than pgvector: ${hit}"
    done < <(grep -niE "${stores}" "${f}" || true)
  done <<<"${deps}"
fi
imports="$(arch_scan "(import|from)[[:space:]].*(${stores}|chromadb)|github\\.com/(qdrant|milvus-io|weaviate)" '' drop '*.go' '*.java' '*.py' '*.ts' '*.svelte')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "imports a vector database other than pgvector: ${line}"
done <<<"${imports}"
arch_done
