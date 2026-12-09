#!/usr/bin/env bash
# Add the installer manifests to the GitHub Release of Kubemoot's own release, as assets, so
# kmctl install fetches exactly the manifests that belong to the chart it installs:
#   installer-manifests.tar.gz   the quickstart manifests (NATS and operator values, the Ollama
#                                manifest, the starter crew), at the paths kmctl reads
#   checksums.txt                SHA-256 of the tarball and of every CRD schema of the release
# Both are listed in assets.tsv for create-github-releases.sh. sign-installer-assets.sh signs
# checksums.txt afterwards, the way kmctl's release signs its own (cosign sign-blob, keyless).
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
manifests=(nats-values.yaml operator-values.yaml ollama.yaml crew/moot.yaml crew/promptmodules.yaml crew/agents.yaml crew/crew.yaml)
for m in "${manifests[@]}"; do
  [ -s "${qs}/${m}" ] || die "${qs}/${m} not found"
done

out="${files}/installer"
rm -rf "$out"
mkdir -p "$out"
tar --sort=name --owner=0 --group=0 --numeric-owner --mtime=@0 -cf - -C "$qs" "${manifests[@]}" \
  | gzip -n > "${out}/installer-manifests.tar.gz"

# The checksums cover the tarball and every schema of the release, by file name.
(
  cd "$out"
  sha256sum installer-manifests.tar.gz > checksums.txt
  if [ -d "../schemas" ]; then
    (cd ../schemas && sha256sum -- *.json) >> checksums.txt
  fi
)

# A second run does not list the files twice.
if [ -f "${files}/assets.tsv" ]; then
  grep -v $'\tinstaller/' "${files}/assets.tsv" > "${files}/assets.tsv.tmp" || true
  mv "${files}/assets.tsv.tmp" "${files}/assets.tsv"
fi
for f in installer-manifests.tar.gz checksums.txt; do
  printf '%s\t%s\n' "$tag" "installer/${f}" >> "${files}/assets.tsv"
done
echo "installer manifests for ${tag}: $(wc -l < "${out}/checksums.txt") checksummed files"
