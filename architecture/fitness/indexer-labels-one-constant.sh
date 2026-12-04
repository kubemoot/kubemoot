#!/usr/bin/env bash
# Rule: indexer-labels-one-constant
# ADL: NEVER [indexer-labels-one-constant] a Go file other than the mesh contract (operator/pkg/mesh) spells the kubemoot.ai/ragsource label or defines the indexer component name as a string literal: the network policy, the RAGSource controller and the mesh read one constant each, so a policy that admits an indexer's pods and the controller that labels them cannot disagree
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep over the operator's production Go.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init indexer-labels-one-constant "${1:-}"
# Engine: grep. The contract file must define both names; no other production Go file may spell the label (exact,
# not the -cleanup or -finalizer keys) or assign a string literal to a constant named for the indexer component.
mesh=operator/pkg/mesh
if ! grep -rqE 'LabelRAGSource[[:space:]]*=[[:space:]]*"kubemoot\.ai/ragsource"' "${mesh}" 2>/dev/null ||
   ! grep -rqE 'ComponentIndexer[[:space:]]*=[[:space:]]*"indexer"' "${mesh}" 2>/dev/null; then
  arch_fail "${mesh} does not define LabelRAGSource and ComponentIndexer, the one constant each of the indexer's labels"
fi
others="$(grep -rnE --include='*.go' --exclude='*_test.go' '"kubemoot\.ai/ragsource"|[cC]omponentIndexer[[:space:]]*=[[:space:]]*"' operator 2>/dev/null | grep -v "^${mesh}/" || true)"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "spells the indexer's label or component name instead of reading the contract's constant: ${line}"
done <<<"${others}"
arch_done
