#!/usr/bin/env bash
# Rule: memory-ompi-import
# ADL: ASSERT [memory-ompi-import] OMPI memory import exists in the operator route and in the dashboard, and passes the spec compliance tests
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init memory-ompi-import "${1:-}"
route=operator/internal/controller/report_server.go
grep -qF 'POST /memory-import/{namespace}/{crew}' "${route}" 2>/dev/null ||
  arch_fail "the operator route POST /memory-import/{namespace}/{crew} is not registered in ${route}"
grep -q 'func (s \*ReportServer) serveMemoryImport' operator/internal/controller/memory_import.go 2>/dev/null ||
  arch_fail "operator/internal/controller/memory_import.go no longer defines serveMemoryImport"
grep -q 'func PlanImport' operator/pkg/crewmemory/ompi/import.go 2>/dev/null ||
  arch_fail "operator/pkg/crewmemory/ompi/import.go no longer defines PlanImport"
grep -qE 'export const POST' dashboard/src/routes/api/kubemoot/crew-memory/import/+server.ts 2>/dev/null ||
  arch_fail "the dashboard route api/kubemoot/crew-memory/import no longer answers POST"
[ -s dashboard/src/lib/crew-memory-import.ts ] || arch_fail "dashboard/src/lib/crew-memory-import.ts is missing"
[ -s dashboard/src/lib/components/memory/MemoryImport.svelte ] || arch_fail "the dashboard's MemoryImport control is missing"
grep -q 'MemoryImport' dashboard/src/routes/crew-memory/+page.svelte 2>/dev/null ||
  arch_fail "the Memory page no longer offers Import"
compliance=operator/pkg/crewmemory/ompi/compliance_import_test.go
tests="TestTheSpecsOwnExamplesImport TestAnImportRefusesWhatTheSpecRequires TestAForgottenIdentifierIsNotRestored TestExportThenImportGivesTheSameFacts"
for t in ${tests}; do
  grep -q "func ${t}(" "${compliance}" 2>/dev/null || arch_fail "${compliance} no longer holds ${t}"
done
if [ "${FAILURES}" -eq 0 ]; then
  (cd operator && go test -short -count=1 -run "^($(tr ' ' '|' <<<"${tests}"))\$" ./pkg/crewmemory/ompi/ >&2) ||
    arch_fail "the OMPI spec compliance tests of the import do not pass"
fi
arch_done
