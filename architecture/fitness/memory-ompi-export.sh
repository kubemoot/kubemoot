#!/usr/bin/env bash
# Rule: memory-ompi-export
# ADL: ASSERT [memory-ompi-export] OMPI memory export exists in the operator route and in the dashboard, and passes the spec compliance tests
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init memory-ompi-export "${1:-}"
route=operator/internal/controller/report_server.go
grep -qF 'GET /memory-export/{namespace}/{crew}' "${route}" 2>/dev/null ||
  arch_fail "the operator route GET /memory-export/{namespace}/{crew} is not registered in ${route}"
grep -q 'func (s \*ReportServer) serveMemoryExport' operator/internal/controller/memory_export.go 2>/dev/null ||
  arch_fail "operator/internal/controller/memory_export.go no longer defines serveMemoryExport"
grep -qE 'export (const|async function|function) GET' dashboard/src/routes/api/kubemoot/crew-memory/export/+server.ts 2>/dev/null ||
  arch_fail "the dashboard route api/kubemoot/crew-memory/export no longer answers GET"
[ -s dashboard/src/lib/crew-memory-export.ts ] || arch_fail "dashboard/src/lib/crew-memory-export.ts is missing"
compliance=operator/pkg/crewmemory/ompi/compliance_test.go
for t in TestTheSpecsOwnExamplesStayValid TestEveryExportedObjectAndTheManifestConformToTheSpec; do
  grep -q "func ${t}(" "${compliance}" 2>/dev/null || arch_fail "${compliance} no longer holds ${t}"
done
if [ "${FAILURES}" -eq 0 ]; then
  (cd operator && go test -short -count=1 -run 'TestTheSpecsOwnExamplesStayValid|TestEveryExportedObjectAndTheManifestConformToTheSpec' ./pkg/crewmemory/ompi/ >&2) ||
    arch_fail "the OMPI spec compliance tests do not pass"
fi
arch_done
