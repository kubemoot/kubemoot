#!/usr/bin/env bash
# Guards the installer files kmctl reads (this directory: models.yaml, ollama.yaml,
# operator-values.yaml, README.md and the rest; Publish Release packs them as
# installer-manifests.tar.gz). They stay checked here, on every change, because kmctl cannot
# see them drift: the Ollama image is pinned by tag and digest, and the README's download
# table repeats the sizes models.yaml holds. The release-tag check of the retired shell
# installer is gone: kmctl install takes its manifests from the release or from --manifests
# (kmctl's TestInstallChartVersionComesFromThePublishedChart covers the chart match).
# Usage: bash quickstart/quickstart-guard.test.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
failures=0

# The quickstart's images are pinned by version tag and sha256 digest (OpenSSF Pinned-Dependencies);
# a floating or tag-only image fails here.
seen=0
while IFS= read -r img; do
  seen=$((seen + 1))
  if [[ "$img" =~ ^[a-z0-9./-]+:[0-9]+\.[0-9]+\.[0-9]+@sha256:[0-9a-f]{64}$ ]]; then echo "ok   pinned image $img"
  else echo "FAIL ollama.yaml image is not pinned by tag and digest: $img"; failures=$((failures + 1)); fi
done < <(sed -nE 's/^[[:space:]]*image:[[:space:]]*//p' "$here/ollama.yaml")
if [ "$seen" -ge 1 ]; then echo "ok   ollama.yaml names an image"; else echo "FAIL ollama.yaml names no image"; failures=$((failures + 1)); fi

# The README's download table repeats the sizes models.yaml holds (one source: models.yaml).
for size in $(sed -nE 's/^[[:space:]]*(- )?sizeGB:[[:space:]]*([0-9.]+).*/\2/p' <(sed -n '/^downloads:/,/^models:/p' "$here/models.yaml")) \
  "$(grep -A3 'ollama: granite4.1:3b' "$here/models.yaml" | sed -nE 's/^[[:space:]]*sizeGB:[[:space:]]*([0-9.]+).*/\1/p')"; do
  if sed -n '/^## What it downloads/,/^## Troubleshooting/p' "$here/README.md" | grep -qF -- "| $size GB"; then echo "ok   README download table has $size GB"
  else echo "FAIL README download table lacks $size GB from models.yaml"; failures=$((failures + 1)); fi
done

[ "$failures" -eq 0 ] || { echo "$failures failed"; exit 1; }
echo "all passed"
