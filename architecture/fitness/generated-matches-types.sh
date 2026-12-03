#!/usr/bin/env bash
# Rule: generated-matches-types
# ADL: ASSERT [generated-matches-types] generated CRDs, RBAC and deepcopy code match the API types and the chart's CRD copy matches the generated CRDs
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init generated-matches-types "${1:-}"
crds=operator/config/crd/bases
chart=operator/chart/kubemoot-operator/crds
if ! { [ -d "${crds}" ] && [ -d "${chart}" ]; }; then
  arch_fail "${crds} or ${chart} is missing"
fi
if [ -d "${crds}" ] && [ -d "${chart}" ]; then
  d="$(diff -rq "${crds}" "${chart}" 2>&1)" || arch_fail "the chart's CRD copy differs from ${crds}: ${d}"
fi
# Regenerate with the Makefile and require the committed files to be what it writes. The generator
# needs the network the first time (controller-gen), so ARCH_REGENERATE=0 turns this half off for a
# developer without it; CI always runs it.
if [ "${ARCH_REGENERATE:-1}" = 1 ] && [ "${FAILURES}" -eq 0 ]; then
  generated=(operator/config/crd/bases operator/chart/kubemoot-operator/crds operator/config/rbac/role.yaml
    operator/chart/kubemoot-operator/templates/rbac.yaml operator/api/v1alpha1/zz_generated.deepcopy.go)
  before="$(git status --porcelain -- "${generated[@]}" 2>/dev/null; git diff -- "${generated[@]}" 2>/dev/null | sha256sum)"
  make -C operator manifests generate >&2 || arch_fail "make manifests generate failed"
  after="$(git status --porcelain -- "${generated[@]}" 2>/dev/null; git diff -- "${generated[@]}" 2>/dev/null | sha256sum)"
  [ "${before}" = "${after}" ] || arch_fail "regenerating changed the committed generated files, so they differ from the API types: run 'cd operator && make manifests generate' and commit"
fi
arch_done
