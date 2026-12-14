#!/usr/bin/env bash
# Rule: tool-gateway-behind-seam
# ADL: NEVER [tool-gateway-behind-seam] code or a chart outside the renderer package names the gateway product's API
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code, arch_read_dependency_files and arch_read_chart_files, judged with grep for the product's API group, kinds and Go module outside the renderer package.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init tool-gateway-behind-seam "${1:-}"

renderer=operator/internal/gateway/agentgateway
group='agentgateway\.dev'
kinds='Agentgateway(Backend|Policy|Parameters)'
module='github\.com/agentgateway'
inside="^\./${renderer}/"

# report <case> <what> <lines>: one failure per line of evidence.
report() {
  local case_id="$1" what="$2" line
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "${case_id}" "${what}: ${line}"
  done <<<"$3"
  return 0
}

# outside <lines>: the evidence lines that are not in the renderer package.
outside() { grep -vE "${inside}" <<<"$1" || true; }

# nothing-read: no renderer package, or no production code. The tree was not checked, so no other case is judged.
code=""
have_code=1
code="$(arch_read_production_code "${group}|${kinds}")" || have_code=0
if [ "${have_code}" -eq 0 ] || [ ! -d "${renderer}" ]; then
  arch_fail nothing-read "the tree holds no renderer package (${renderer}) or no production code, so nothing was checked"
  arch_done
  exit 0
fi

# renderer-package (allowed): the renderer package names the API group and kinds; it is filtered out of the two code cases.
# comments-not-read, tests-not-read (allowed): the readers drop comment lines and test files.
# our-package-name (allowed): a use of the renderer package by its Go name names no group or kind, so it never matches.
code="$(outside "${code}")"

# api-group-in-code
report api-group-in-code "production code names the product's API group" "$(grep -iE "${group}" <<<"${code}" || true)"

# kind-in-code
report kind-in-code "production code names a product kind" "$(grep -iE "${kinds}" <<<"${code}" || true)"

# go-module
if deps="$(arch_read_dependency_files "${module}")"; then
  report go-module "a dependency file names the product's Go module" "${deps}"
else
  arch_fail go-module "the tree holds no dependency file, so nothing was checked"
fi

# chart-template: Chart.yaml (chart-dependency, allowed) and templates/rbac.yaml are skipped.
if charts="$(arch_read_chart_files "${group}|${kinds}")"; then
  charts="$(grep -vE '^[^:]+/Chart\.yaml:|^[^:]+/templates/rbac\.yaml:' <<<"${charts}" || true)"
  report chart-template "a chart names the product's API group or a kind" "${charts}"
else
  arch_fail chart-template "the tree holds no chart, so nothing was checked"
fi
arch_done
