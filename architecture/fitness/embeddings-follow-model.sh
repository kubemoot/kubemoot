#!/usr/bin/env bash
# Rule: embeddings-follow-model
# ADL: ASSERT [embeddings-follow-model] an index is rebuilt when its embedding model, server, identity or fingerprint changes: the producer comparison covers all four, the fingerprint is compared by cosine similarity against a tolerance and never by a hash, and the tests for identity change, fingerprint change, tolerance and probe disagreement are kept, and after every deploy reconciles, each RAGSource's recorded index (status.index, or the status.building beside it while a rebuild runs) names the model, server, identity and fingerprint its EmbeddingModel reports now
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Tier: runtime. Engine: grep over operator/internal (the comparison, the fingerprint package and the named tests), and for
# the live half kubectl and jq (lib/embeddings-follow-model.jq). The static half always reads a source tree. The live half
# reads the cluster the current kubectl context points at when given no argument, and the recording in a directory holding
# ragsources.json and embeddingmodels.json (healthy/ and the violation fixtures, offline). An argument that is a source tree
# is the static half alone, which is how the source fixtures run.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
# A recording directory is made absolute before arch_init changes into the repository; the static half then reads this one.
src="${1:-}"
live=cluster
root="${1:-}"
if [ -n "${src}" ]; then
  if [ -f "${src}/ragsources.json" ] || [ -f "${src}/embeddingmodels.json" ]; then
    src="$(cd "${src}" 2>/dev/null && pwd)" || src="/nonexistent-recording-dir"
    live=recording
    root=""
  else
    live=none
  fi
fi
arch_init embeddings-follow-model "${root}"
# Engine: grep over the operator's producer comparison, its fingerprint package and its tests. The comparison must cover
# the model, the server, the identity and the fingerprint; the fingerprint is compared by cosine similarity against a
# named tolerance and the package imports no hash; and the tests that prove the behavior are named and kept (the
# tests-no-silent-removal rule then guards their removal).
index=operator/internal/controller/ragsource_index.go
fpkg=operator/internal/fingerprint/fingerprint.go
if [ ! -f "${index}" ]; then
  arch_fail "${index} is missing, so nothing can be checked"
else
  producer="$(awk '/^func sameProducer\(/{p=1} p{print} p&&/^}/{exit}' "${index}")"
  for part in 'a.Model == b.Model' 'a.Server == b.Server' 'identitiesMatch(' 'fingerprintsMatch('; do
    grep -qF "${part}" <<<"${producer}" || arch_fail "${index}: sameProducer does not compare by ${part}"
  done
fi
if [ ! -f "${fpkg}" ]; then
  arch_fail "${fpkg} is missing, so nothing can be checked"
else
  grep -qE '^const Tolerance = ' "${fpkg}" || arch_fail "${fpkg} has no named Tolerance for the similarity of two measurements"
  grep -q 'func cosine(' "${fpkg}" || arch_fail "${fpkg} does not compare measurements by cosine similarity"
  if grep -hE '"(crypto/[a-z0-9]+|hash/[a-z0-9]+)"' operator/internal/fingerprint/*.go 2>/dev/null | grep -qv '^[[:space:]]*//'; then
    arch_fail "operator/internal/fingerprint imports a hash: the same weights give slightly different floats on another accelerator, so a fingerprint is never compared by a hash"
  fi
fi
for t in TestTheSameWeightsOnAnotherAcceleratorStayWithinTheTolerance TestAnotherRevisionOrQuantizationFallsBelowTheTolerance \
  TestSameProducerSeesAChangedIdentityOrFingerprint TestChangedWeightsRebuildTheIndexBesideTheOldOne \
  TestANewFingerprintRebuildsTheIndexBesideTheOldOne TestAJobWhoseModelChangedWhileItRanFails \
  TestABuildWaitsAndAsksForAnotherMeasurementWhenTheModelHasChanged; do
  grep -rqE "^func ${t}\(" operator/internal --include='*_test.go' || arch_fail "the test ${t} is gone: nothing proves that an index follows its model"
done
# The live half: after a deploy reconciles, each recorded index follows the EmbeddingModel it was built from.
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT
case "${live}" in
recording)
  for f in ragsources embeddingmodels; do
    if [ -s "${src}/${f}.json" ]; then cp "${src}/${f}.json" "${work}/${f}.json"
    else arch_fail "${src}/${f}.json is missing or empty, so nothing can be checked"; fi
  done ;;
cluster)
  kubectl get ragsources -A -o json >"${work}/ragsources.json" || arch_fail "kubectl could not list RAGSources"
  kubectl get embeddingmodels -A -o json >"${work}/embeddingmodels.json" || arch_fail "kubectl could not list EmbeddingModels" ;;
esac
if [ "${live}" != none ] && [ "${FAILURES}" -eq 0 ]; then
  bad="$(jq -nr --slurpfile sources "${work}/ragsources.json" --slurpfile models "${work}/embeddingmodels.json" \
    -f "${ARCH_DIR}/fitness/lib/embeddings-follow-model.jq")" || arch_fail "the recordings are not readable JSON (jq said the above)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "${line}"
  done <<<"${bad:-}"
fi
arch_done
