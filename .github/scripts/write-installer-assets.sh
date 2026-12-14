#!/usr/bin/env bash
# Add the installer manifests to the GitHub Release of Kubemoot's own release, as assets, so
# kubectl kmoot install fetches exactly the manifests that belong to the chart it installs:
#   installer-manifests.tar.gz   the quickstart manifests (the NATS chart pin, NATS and operator values, the Ollama
#                                manifest, the suggested models, the starter crew), at the paths kmoot reads
#   checksums.txt                SHA-256 of the tarball
# Both are listed in assets.tsv for create-github-releases.sh. sign-installer-assets.sh makes the same
# two files in the signing job and signs checksums.txt, the way kmoot's release signs its own (cosign
# sign-blob, keyless); attach-installer-signature.sh adds that signature to the release files once the
# two checksums.txt are byte-identical, which the reproducible tarball guarantees.
#
# The tarball is reproducible: sorted names, no owner, the time of the epoch, no gzip name.
#
# Usage: write-installer-assets.sh RELEASE_FILES SOURCE_DIR TAG
#   SOURCE_DIR   the checkout of the release's source (the directory that holds quickstart/)
#   TAG          the release the assets belong to (operator-chart-vX.Y.Z)
set -euo pipefail

usage="usage: write-installer-assets.sh RELEASE_FILES SOURCE_DIR TAG"
files="${1:?${usage}}"
source_dir="${2:?${usage}}"
tag="${3:?${usage}}"

die() { echo "ERROR: $*" >&2; exit 1; }

qs="${source_dir}/quickstart"
manifests=(nats-chart/Chart.yaml nats-values.yaml operator-values.yaml ollama.yaml models.yaml crew/moot.yaml crew/promptmodules.yaml crew/agents.yaml crew/crew.yaml)
for m in "${manifests[@]}"; do
  [ -s "${qs}/${m}" ] || die "${qs}/${m} not found"
done

out="${files}/installer"
rm -rf "$out"
mkdir -p "$out"
tar --sort=name --owner=0 --group=0 --numeric-owner --mtime=@0 -cf - -C "$qs" "${manifests[@]}" \
  | gzip -n > "${out}/installer-manifests.tar.gz"

(cd "$out" && sha256sum installer-manifests.tar.gz > checksums.txt)

# A second run does not list the files twice.
if [ -f "${files}/assets.tsv" ]; then
  grep -v $'\tinstaller/' "${files}/assets.tsv" > "${files}/assets.tsv.tmp" || true
  mv "${files}/assets.tsv.tmp" "${files}/assets.tsv"
fi
for f in installer-manifests.tar.gz checksums.txt; do
  printf '%s\t%s\n' "$tag" "installer/${f}" >> "${files}/assets.tsv"
done
echo "installer manifests for ${tag}: $(wc -l < "${out}/checksums.txt") checksummed files"
