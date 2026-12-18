#!/usr/bin/env bash
# Rule: every-kind-has-a-view
# ADL: NEVER [every-kind-has-a-view] a custom resource kind defined in the operator's CRD definitions has no page in the dashboard: no list page and no detail page under the dashboard routes, found at the kind's plural, or the name the map of renamed routes gives, as a directory holding a +page.svelte and a directory named name in square brackets holding another
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_config over the CRD definitions for each kind's plural, test -f over the dashboard route directories for its pages, and grep over the dashboard page test.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init every-kind-has-a-view "${1:-}"
routes=dashboard/src/routes
crds=operator/config/crd/bases
page_test=dashboard/src/routes/resource-view-pages.test.ts

# The map of renamed routes: the route directory of a kind whose directory is not its plural.
route_alias() {
  case "$1" in
    moots) echo moot ;;
    mcpserverreports) echo mcpreports ;;
    kubemootconfigs) echo config ;;
  esac
}

# The kinds' plurals: spec.names.plural of every CRD definition, one per line.
plurals() {
  local lines
  lines="$(arch_read_production_config '^[[:space:]]+plural:')" || return 1
  grep -F "./${crds}/" <<<"${lines}" | awk -F'plural:' 'NF > 1 { gsub(/[[:space:]"]/, "", $2); print $2 }' | LC_ALL=C sort -u
}

# has_list <plural> and has_detail <plural>: the page is at the plural or at the name the map of renamed routes gives.
has_list() {
  local dir
  for dir in "$1" "$(route_alias "$1")"; do
    [ -z "${dir}" ] || [ ! -f "${routes}/${dir}/+page.svelte" ] || return 0
  done
  return 1
}
has_detail() {
  local dir
  for dir in "$1" "$(route_alias "$1")"; do
    [ -z "${dir}" ] || [ ! -f "${routes}/${dir}/[name]/+page.svelte" ] || return 0
  done
  return 1
}

# check_kind <plural>: the cases no-page, no-list-page and no-detail-page.
check_kind() {
  local kind="$1" list=0 detail=0
  has_list "${kind}" && list=1
  has_detail "${kind}" && detail=1
  # every-kind-has-a-view/singleton-one-page: the KubemootConfig is one object, so its one page is both its list page and its detail page.
  if [ "${kind}" = kubemootconfigs ] && [ "${list}" -eq 1 ]; then detail=1; fi
  # every-kind-has-a-view/cluster-scoped-needs-pages: scope exempts nothing, so no scope is read.
  # every-kind-has-a-view/renamed-routes: has_list and has_detail look under the mapped name as well as the plural.
  if [ "${list}" -eq 0 ] && [ "${detail}" -eq 0 ]; then
    arch_fail no-page "the kind ${kind} has neither a list page nor a detail page under ${routes}"
  elif [ "${list}" -eq 0 ]; then
    arch_fail no-list-page "the kind ${kind} has a detail page and no list page under ${routes}"
  elif [ "${detail}" -eq 0 ]; then
    arch_fail no-detail-page "the kind ${kind} has a list page and no detail page under ${routes}"
  fi
}

# every-kind-has-a-view/nothing-read: a tree with no CRD definition fails with this case alone, and the page cases are not judged.
kinds="$(plurals)" || kinds=""
if [ -z "${kinds}" ]; then
  arch_fail nothing-read "no CRD definition under ${crds}, so nothing was checked"
else
  while IFS= read -r kind; do
    check_kind "${kind}"
  done <<<"${kinds}"
fi

# every-kind-has-a-view/exemption-list: the page test holds no constant named for kinds that go without a page.
if [ -f "${page_test}" ]; then
  names='(const|let|var)[[:space:]]+[A-Za-z0-9_]*(no_?page|without|exempt|missing|skip|exclud|unviewed|not_?viewed|hidden|ignore)[A-Za-z0-9_]*'
  hits="$(grep -nEi "${names}" "${page_test}" | grep -vE '^[0-9]+:[[:space:]]*(//|\*|/\*)' || true)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail exemption-list "${page_test}:${line}"
  done <<<"${hits}"
fi
arch_done
