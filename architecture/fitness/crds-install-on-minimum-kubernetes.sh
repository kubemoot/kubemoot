#!/usr/bin/env bash
# Rule: crds-install-on-minimum-kubernetes
# ADL: ASSERT [crds-install-on-minimum-kubernetes] the operator's make test-short starts an API server at MIN_K8S_VERSION and installs every chart CRD on it (operator/internal/crdinstall), and the install docs state that same minimum as Kubernetes MAJOR.MINOR or later
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init crds-install-on-minimum-kubernetes "${1:-}"
# Engine: grep and sed over the Makefile, the test file and the install docs. The test itself
# (go test, run by make verify) does the installing; this function proves it is wired in and that
# the documented minimum is the one it tests.
makefile=operator/Makefile
testfile=operator/internal/crdinstall/crds_min_version_test.go
docs=docs/introduction/installation.md
min="$(sed -nE 's/^MIN_K8S_VERSION[[:space:]]*\?=[[:space:]]*([0-9]+\.[0-9]+)(\.[0-9]+)?[[:space:]]*$/\1/p' "${makefile}" 2>/dev/null | head -n 1)"
if [ -z "${min}" ]; then
  arch_fail "${makefile} sets no MIN_K8S_VERSION, so no API server version is named for the CRD install check"
else
  recipe="$(awk '/^test-short:/ { on = 1; next } on && /^\t/ { print; next } on { exit }' "${makefile}")"
  if ! { grep -q 'MIN_K8S_VERSION' <<<"${recipe}" && grep -q 'KUBEMOOT_MIN_K8S_ASSETS' <<<"${recipe}"; }; then
    arch_fail "the test-short recipe of ${makefile} does not fetch an API server at MIN_K8S_VERSION and hand it to the tests as KUBEMOOT_MIN_K8S_ASSETS, so the short CI never installs the CRDs on the minimum Kubernetes"
  fi
  grep -qE "Kubernetes ${min//./\\.} or later" "${docs}" 2>/dev/null ||
    arch_fail "${docs} does not say 'Kubernetes ${min} or later', so the documented minimum differs from the tested ${min}"
fi
if [ ! -f "${testfile}" ]; then
  arch_fail "${testfile} does not exist, so no test installs the chart CRDs on the minimum Kubernetes"
else
  # A local run without the assets may skip; a CI run must fail. Any skip other than the one
  # Skipf behind the unset-assets check, and a test with no CI Fatalf before it, is a violation.
  skips="$(grep -cE 't\.Skip(Now|f)?\(' "${testfile}")"
  if ! { grep -q 'chart.*kubemoot-operator.*crds' "${testfile}" && grep -q 'env.Start()' "${testfile}" &&
    grep -q 'os.Getenv("CI")' "${testfile}" && grep -q 't\.Fatalf("%s is not set in CI' "${testfile}" && [ "${skips}" -le 1 ]; }; then
    arch_fail "${testfile} does not start an API server on the chart's crds directory, does not fail (t.Fatalf) when CI is set and the minimum-version API server is missing, or skips (t.Skip, t.Skipf, t.SkipNow) more than the one local-only skip"
  fi
fi
arch_done
