#!/usr/bin/env bash
# Rule: tool-gateway-behind-seam
# ADL: NEVER [tool-gateway-behind-seam] code or a chart outside the renderer package names the gateway product's API
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code, arch_read_dependency_files and arch_read_chart_files, judged line by line with bash extended regular expressions.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init tool-gateway-behind-seam "${1:-}"

renderer=operator/internal/gateway/agentgateway
group='agentgateway\.dev'
kinds='Agentgateway(Backend|Policy|Parameters)'
module='github\.com/agentgateway'

# judge <case> <what> <want> <skip> <hits>: every evidence line (./path:line:text) whose text matches want fails the case, unless its
# path matches skip. The match is case-sensitive: the kinds are written in one form.
judge() {
  local id="$1" what="$2" want="$3" skip="$4" hits="$5" line path text
  while IFS= read -r line; do
    [ -n "${line}" ] || continue
    path="${line%%:*}"
    text="${line#*:}"
    text="${text#*:}"
    if [ -n "${skip}" ] && [[ ${path#./} =~ ${skip} ]]; then continue; fi
    if [[ ${text} =~ ${want} ]]; then arch_fail "${id}" "${what}: ${line}"; fi
  done <<<"${hits}"
}

# nothing-read: no renderer package, or no production code at all, means nothing was checked.
code=""
if ! code="$(arch_read_production_code "${group}|${kinds}")"; then
  arch_fail nothing-read "the tree holds no production code, so nothing was checked"
fi
[ -d "${renderer}" ] || arch_fail nothing-read "${renderer} is missing, so nothing was checked"

# api-group-in-code and kind-in-code: production code outside the renderer package names the group or a kind. The renderer package is
# skipped (renderer-package), a comment line is never in the evidence (comments-not-read) and a test file is never read (tests-not-read).
# A line that only uses the package by its Go name names neither (our-package-name).
inside="^${renderer}/"
judge api-group-in-code "production code outside the renderer package names the product's API group" "${group}" "${inside}" "${code}"
judge kind-in-code "production code outside the renderer package names one of the product's kinds" "${kinds}" "${inside}" "${code}"

# go-module: a dependency file names the product's Go module.
if deps="$(arch_read_dependency_files "${module}")"; then
  judge go-module "a dependency file names the product's Go module" "${module}" "" "${deps}"
fi

# chart-template: a chart file other than the two skipped paths names the group or a kind. Chart.yaml installs the product
# (chart-dependency) and templates/rbac.yaml is the operator's generated role.
if charts="$(arch_read_chart_files "${group}|${kinds}")"; then
  skip='(^|/)Chart\.yaml$|/templates/rbac\.yaml$'
  judge chart-template "a chart file names the product's API group" "${group}" "${skip}" "${charts}"
  judge chart-template "a chart file names one of the product's kinds" "${kinds}" "${skip}" "${charts}"
fi
arch_done
