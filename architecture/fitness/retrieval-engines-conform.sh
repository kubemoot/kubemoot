#!/usr/bin/env bash
# Rule: retrieval-engines-conform
# ADL: ASSERT [retrieval-engines-conform] the conformance suite runs in CI against every retrieval engine this repository ships, the Go and the Python query service, through one endpoint-taking test, and the Go engine also runs it in process
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep over the suite, its CI workflow and the in-process test.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init retrieval-engines-conform "${1:-}"
# Engine: grep. The retrieval engines this repository ships are the directories query-service-go (Go) and query-service
# (Python). The suite is query-service-go/conformance; its one endpoint-taking test, TestEndpoint, is run by the CI
# workflow once for each engine, and the Go engine also runs the suite in process. A missing piece is a failure.
suite=query-service-go/conformance
workflow=.github/workflows/ci-retrieval-conformance.yaml
inproc=query-service-go/internal/api/conformance_test.go
if ! { [ -f "${suite}/conformance.go" ] && grep -q '^func Run(' "${suite}/conformance.go"; }; then
  arch_fail "${suite}/conformance.go has no Run: the suite is missing"
fi
if ! { [ -f "${suite}/endpoint_test.go" ] && grep -q 'func TestEndpoint(' "${suite}/endpoint_test.go"; }; then
  arch_fail "${suite} has no TestEndpoint, the test that takes an endpoint"
fi
if [ ! -f "${workflow}" ]; then
  arch_fail "${workflow} is missing, so CI does not run the suite against the engines"
else
  for engine in query-service-go query-service; do
    [ -d "${engine}" ] || { arch_fail "${engine} is not here: the rule names the engines this repository ships"; continue; }
    grep -qE "^[[:space:]]+- '${engine}/\*\*'" "${workflow}" || arch_fail "${workflow} does not run when ${engine} changes"
  done
  runs="$(grep -c 'go test .*-run TestEndpoint' "${workflow}" || true)"
  [ "${runs}" -ge 2 ] || arch_fail "${workflow} runs TestEndpoint ${runs} time(s); it must run against both the Go and the Python engine"
  grep -q 'KUBEMOOT_CONFORMANCE_ENDPOINT: .*/sources/' "${workflow}" || arch_fail "${workflow} does not point the suite at the Go query service (/sources/<name>/mcp)"
  grep -q 'query-service\.py' "${workflow}" || arch_fail "${workflow} does not start the Python query service the suite is pointed at"
fi
if [ ! -f "${inproc}" ] || ! grep -q 'conformance\.Run(' "${inproc}"; then
  arch_fail "${inproc} does not run the suite against the Go engine in process"
fi
arch_done
