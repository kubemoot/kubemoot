#!/usr/bin/env bash
# Prints the inventory of the surface users rely on, one `kind<TAB>name` line each, sorted:
# HTTP routes (Go handlers and the dashboard's route files), MCP tools, CRD fields and chart values.
# Generated from adl/surface.adl by prompts/generate-fitness.md.
# Usage: fitness/lib/surface-inventory.sh [root]
set -u
for t in yq jq; do command -v "$t" >/dev/null || { echo "surface-inventory: $t is required" >&2; exit 2; }; done
cd "$(cd "${1:-$(dirname "${BASH_SOURCE[0]}")/../../..}" && pwd)" || exit 2
export LC_ALL=C

top() { local t="${1#./}"; echo "${t%%/*}"; }

prod_go() {
  grep -rIlE --include='*.go' --exclude-dir=node_modules --exclude-dir=.git --exclude-dir=architecture \
    --exclude-dir=testdata -e "$1" . 2>/dev/null | grep -v '_test\.go$' | sort || true
}

go_routes() {
  local f
  while IFS= read -r f; do
    grep -oE '(Handle(Func)?\(|^[[:space:]]*\{)"((GET|POST|PUT|PATCH|DELETE|HEAD) )?/[^"]*"' "$f" |
      sed -E 's/^[^"]*"//; s/"$//' | sed "s|^|go-route\t$(top "$f")\t|"
  done < <(prod_go 'Handle(Func)?\("|^[[:space:]]*\{"(GET|POST|PUT|PATCH|DELETE|HEAD) /')
}

dashboard_routes() {
  local f dir methods
  [ -d dashboard/src/routes ] || return 0
  while IFS= read -r f; do
    dir="${f#dashboard/src/routes}"
    dir="${dir%/+server.ts}"
    methods="$(grep -oE 'export (const|async function|function) (GET|POST|PUT|PATCH|DELETE)' "$f" | awk '{print $NF}' | sort -u | paste -sd, -)"
    for m in ${methods//,/ }; do printf 'dashboard-route\t%s\t%s\n' "${dir:-/}" "${m}"; done
  done < <(find dashboard/src/routes -name '+server.ts' | sort)
  find dashboard/src/routes -name '+page.svelte' | sort | while IFS= read -r f; do
    dir="${f#dashboard/src/routes}"
    printf 'dashboard-page\t%s\n' "${dir%/+page.svelte}"
  done
}

mcp_tools() {
  local f
  while IFS= read -r f; do
    grep -oE '(^[[:space:]]*(const )?[tT]ool[A-Za-z]*[[:space:]]*=[[:space:]]*"[a-z][a-z0-9_]+"|Name:[[:space:]]*"[a-z][a-z0-9_]+")' "$f" |
      sed -E 's/.*"([a-z][a-z0-9_]+)"/\1/' | sed "s|^|mcp-tool\t$(top "$f")\t|"
  done < <(prod_go '[tT]ool[A-Za-z]*[[:space:]]*=[[:space:]]*"[a-z]|Name:[[:space:]]*"[a-z]' | grep -E '^\./(scheduling-mcp|accelerator-mcp|workspace-access|code-sandbox|mcp-gateway|query-service-go|crew-liaison)/')
}

crd_fields() {
  local f
  for f in operator/config/crd/bases/*.yaml; do
    [ -e "$f" ] || continue
    yq -o=json '.' "$f" | jq -r '
      def walk_props($p):
        ((.properties // {}) | to_entries[]) as $e
        | ($p + "." + $e.key) as $q
        | $q, ($e.value | (if .type == "array" then (.items // {}) else . end) | walk_props($q));
      .spec.names.kind as $k
      | .spec.versions[]
      | .schema.openAPIV3Schema // {} | walk_props($k)' | sed "s|^|crd-field\t|"
  done
}

chart_values() {
  local f name
  for f in operator/chart/kubemoot-operator/values.yaml dashboard/charts/kubemoot-dashboard/values.yaml vllm/charts/kubemoot-vllm/values.yaml; do
    [ -e "$f" ] || continue
    name="$(basename "$(dirname "$f")")"
    yq -o=json '.' "$f" | jq -r '[paths | map(if type == "number" then "[]" else . end) | join(".")] | unique[]' |
      sed "s|^|chart-value\t${name}\t|"
  done
}

{ go_routes; dashboard_routes; mcp_tools; crd_fields; chart_values; } | sort -u
