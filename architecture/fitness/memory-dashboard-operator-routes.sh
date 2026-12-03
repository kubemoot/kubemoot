#!/usr/bin/env bash
# Rule: memory-dashboard-operator-routes
# ADL: ASSERT [memory-dashboard-operator-routes] the URLs the dashboard builds for the memory export and the memory import match a route in the operator's route table, with the same method and the same path segments
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep and sed. Each dashboard route's upstream URL is shaped as a path with {} for every
# interpolated segment and compared with the operator's route pattern shaped the same way.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init memory-dashboard-operator-routes "${1:-}"
table=operator/internal/controller/report_server.go
dash=dashboard/src/routes/api/kubemoot/crew-memory
check() { # name method
  local name="$1" method="$2" file="${dash}/$1/+server.ts" built served
  if [ ! -s "${file}" ]; then arch_fail "${file} is missing"; return; fi
  if ! grep -qE "export const ${method}\b" "${file}"; then arch_fail "${file} no longer answers ${method}"; fi
  built="$(grep -oE 'operatorReportBase\(\)\}/memory-'"${name}"'/[^?`]*' "${file}" | head -n 1 | sed -E 's/^operatorReportBase\(\)\}//; s/\$\{[^}]*\}/{}/g')"
  if [ -z "${built}" ]; then arch_fail "${file} builds no memory-${name} URL on the operator's report base"; return; fi
  served="$(grep -oE '"'"${method}"' /memory-'"${name}"'/[^"]*"' "${table}" | head -n 1 | tr -d '"' | sed -E 's/^[A-Z]+ //; s/\{[a-z]+\}/{}/g')"
  if [ -z "${served}" ]; then arch_fail "the operator's route table in ${table} has no ${method} /memory-${name} route"; return; fi
  [ "${built}" = "${served}" ] || arch_fail "the dashboard builds ${built} for the memory ${name}, but the operator serves ${method} ${served}"
}
check export GET
check import POST
arch_done
