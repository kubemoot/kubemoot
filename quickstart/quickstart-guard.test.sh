#!/usr/bin/env bash
# Guards the installer files kmoot reads (this directory: models.yaml, ollama.yaml,
# operator-values.yaml, README.md and the rest; Publish Release packs them as
# installer-manifests.tar.gz). They stay checked here, on every change, because kmoot cannot
# see them drift: the Ollama image is pinned by tag and digest, and the README's download
# table repeats the sizes models.yaml holds. The release-tag check of the retired shell
# installer is gone: kubectl kmoot install takes its manifests from the release or from --manifests
# (kmoot's TestInstallChartVersionComesFromThePublishedChart covers the chart match).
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

# The CPU Ollama keeps its models on a PersistentVolumeClaim, so a restart does not download them
# again: the claim exists, the Deployment mounts it where Ollama keeps models (/root/.ollama), and
# the strategy is Recreate (a ReadWriteOnce volume cannot be held by two pods in a rolling update).
oll="$here/ollama.yaml"
guard_ok() { if [ "$2" = ok ]; then echo "ok   $1"; else echo "FAIL $1"; failures=$((failures + 1)); fi; }
pvc="$(yq -N 'select(.kind == "PersistentVolumeClaim" and .metadata.name == "ollama-models" and .metadata.namespace == "ollama") | .spec.accessModes[0]' "$oll")"
guard_ok "ollama.yaml has the ollama-models claim, ReadWriteOnce" "$([ "$pvc" = ReadWriteOnce ] && echo ok)"
guard_ok "the claim names no storageClassName (the cluster default)" "$([ "$(yq -N 'select(.kind == "PersistentVolumeClaim") | .spec | has("storageClassName")' "$oll")" = false ] && echo ok)"
guard_ok "the claim requests 10Gi" "$([ "$(yq -N 'select(.kind == "PersistentVolumeClaim") | .spec.resources.requests.storage' "$oll")" = 10Gi ] && echo ok)"
vol="$(yq -N 'select(.kind == "Deployment") | .spec.template.spec.volumes[] | select(.persistentVolumeClaim.claimName == "ollama-models") | .name' "$oll")"
mnt="$(yq -N "select(.kind == \"Deployment\") | .spec.template.spec.containers[0].volumeMounts[] | select(.name == \"${vol:-none}\") | .mountPath" "$oll")"
guard_ok "the Deployment mounts the claim at /root/.ollama" "$([ "$mnt" = /root/.ollama ] && echo ok)"
guard_ok "the Deployment strategy is Recreate" "$([ "$(yq -N 'select(.kind == "Deployment") | .spec.strategy.type' "$oll")" = Recreate ] && echo ok)"
guard_ok "no emptyDir holds the models" "$([ -z "$(yq -N "select(.kind == \"Deployment\") | .spec.template.spec.volumes[] | select(.name == \"${vol:-none}\" and has(\"emptyDir\"))" "$oll")" ] && echo ok)"

# The CPU Ollama serves every model at the window kmoot declares for it (8192): without the setting
# Ollama keeps its 4096 default and drops the oldest tokens, the system prompt first, without an error.
ctx="$(yq -N 'select(.kind == "Deployment") | .spec.template.spec.containers[0].env[] | select(.name == "OLLAMA_CONTEXT_LENGTH") | .value' "$oll")"
guard_ok "the CPU Ollama serves a context of 8192 (OLLAMA_CONTEXT_LENGTH)" "$([ "$ctx" = 8192 ] && echo ok)"

# The README's download table repeats the sizes models.yaml holds (one source: models.yaml).
for size in $(sed -nE 's/^[[:space:]]*(- )?sizeGB:[[:space:]]*([0-9.]+).*/\2/p' <(sed -n '/^downloads:/,/^models:/p' "$here/models.yaml")) \
  "$(grep -A3 'ollama: granite4.1:3b' "$here/models.yaml" | sed -nE 's/^[[:space:]]*sizeGB:[[:space:]]*([0-9.]+).*/\1/p')"; do
  if sed -n '/^## What it downloads/,/^## Troubleshooting/p' "$here/README.md" | grep -qF -- "| $size GB"; then echo "ok   README download table has $size GB"
  else echo "FAIL README download table lacks $size GB from models.yaml"; failures=$((failures + 1)); fi
done

[ "$failures" -eq 0 ] || { echo "$failures failed"; exit 1; }
echo "all passed"
