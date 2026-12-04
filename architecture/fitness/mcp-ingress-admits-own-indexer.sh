#!/usr/bin/env bash
# Rule: mcp-ingress-admits-own-indexer
# ADL: NEVER [mcp-ingress-admits-own-indexer] an MCPServer's ingress policy admits every indexer, or none: it admits the indexer Job pods of that server's own generated tool-index RAGSource only (same namespace, component indexer AND the kubemoot.ai/ragsource label equal to that RAGSource's name), on the port its Service exposes, so the tool index can read the server and no other indexer can
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: awk and grep over the operator's network policy package and the MCPServer controller.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init mcp-ingress-admits-own-indexer "${1:-}"
# Engine: a tree without the netpol ingress file or the controller's spec builder fails. The indexer peer is built in
# one function, which must name both the component and the RAGSource label; MCPServerIngress must use it; nothing else
# in the package may select the indexer component, which would admit every indexer; the controller must name the
# tool-index RAGSource and the Service port in the spec it hands the policy.
ingress=operator/internal/netpol/ingress.go
ctl=operator/internal/controller/netpol_workloads.go
if [ ! -f "${ingress}" ] || [ ! -f "${ctl}" ]; then
  arch_fail "${ingress} or ${ctl} is missing, so the MCPServer ingress policy cannot be checked"
else
  body_of() { awk -v sig="$1" 'index($0, sig) == 1 {f=1} f {print} f && /^}/ {exit}' "$2"; }
  peer="$(body_of 'func toolIndexerPeer(' "${ingress}")"
  if [ -z "${peer}" ]; then
    arch_fail "${ingress} has no toolIndexerPeer, so the server's own indexer is not admitted"
  else
    grep -q 'ComponentIndexer' <<<"${peer}" || arch_fail "toolIndexerPeer does not select the indexer component"
    grep -q 'LabelRAGSource' <<<"${peer}" || arch_fail "toolIndexerPeer does not select by the RAGSource label, so it would admit every indexer"
  fi
  serve="$(body_of 'func MCPServerIngress(' "${ingress}")"
  grep -q 'toolIndexerPeer(' <<<"${serve}" || arch_fail "MCPServerIngress does not admit the server's own tool indexer"
  grep -q 'ToolIndex' <<<"${serve}" || arch_fail "MCPServerIngress does not decide the indexer peer from the server's tool index"
  # Any selection of the indexer component outside toolIndexerPeer admits more than the one RAGSource's indexer.
  outside="$(grep -rn 'ComponentIndexer' operator/internal/netpol --include='*.go' 2>/dev/null | grep -v '_test.go' | grep -v 'ingress.go' | grep -vE ':[0-9]+:[[:space:]]*(//|ComponentIndexer[[:space:]]*=)' || true)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "selects the indexer component outside toolIndexerPeer: ${line}"
  done <<<"${outside}"
  count="$(grep -c 'ComponentIndexer' "${ingress}")"
  inpeer="$(grep -c 'ComponentIndexer' <<<"${peer}")"
  [ "${count}" -le "${inpeer}" ] || arch_fail "${ingress} selects the indexer component outside toolIndexerPeer"
  spec="$(body_of 'func mcpServerIngressSpec(' "${ctl}")"
  if ! grep -q 'ToolIndex' <<<"${spec}" || ! grep -q 'mcpServerServicePort' <<<"${spec}"; then
    arch_fail "${ctl} does not give the policy the tool-index RAGSource and the Service port"
  fi
fi
arch_done
