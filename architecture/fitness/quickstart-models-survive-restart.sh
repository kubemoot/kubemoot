#!/usr/bin/env bash
# Rule: quickstart-models-survive-restart
# ADL: NEVER [quickstart-models-survive-restart] quickstart/ollama.yaml keeps the model server's models anywhere a restart loses them
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Cases: no-claim models-on-emptydir scratch-emptydir wrong-path rolling-update
# Engine: yq over quickstart/ollama.yaml.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init quickstart-models-survive-restart "${1:-}"
manifest=quickstart/ollama.yaml
if [ ! -f "${manifest}" ]; then
  arch_fail "${manifest} does not exist, so nothing can be checked"
  arch_done
fi

deploy() { yq -N "select(.kind == \"Deployment\") | $1" "${manifest}" 2>/dev/null; }

# wrong-path: some volume is mounted at /root/.ollama; its name leads to the volume that holds the models.
name="$(deploy '.spec.template.spec.containers[].volumeMounts[] | select(.mountPath == "/root/.ollama") | .name' | head -n 1)"
if [ -z "${name}" ]; then
  arch_fail wrong-path "the container mounts no volume at /root/.ollama"
elif [ -n "$(deploy ".spec.template.spec.volumes[] | select(.name == \"${name}\" and has(\"emptyDir\")) | .name")" ]; then
  # models-on-emptydir: that volume, and only that one, is judged; an emptyDir at another path is scratch space.
  arch_fail models-on-emptydir "the volume ${name} mounted at /root/.ollama is an emptyDir"
elif [ "$(deploy ".spec.template.spec.volumes[] | select(.name == \"${name}\") | .persistentVolumeClaim.claimName" | head -n 1)" != ollama-models ]; then
  arch_fail no-claim "the volume ${name} mounted at /root/.ollama is not backed by the claim ollama-models"
fi
[ -n "$(yq -N 'select(.kind == "PersistentVolumeClaim" and .metadata.name == "ollama-models") | .metadata.name' "${manifest}" 2>/dev/null)" ] ||
  arch_fail no-claim "${manifest} holds no PersistentVolumeClaim named ollama-models"

# rolling-update: the Deployment strategy is Recreate.
strategy="$(deploy '.spec.strategy.type' | head -n 1)"
[ "${strategy}" = Recreate ] || arch_fail rolling-update "the Deployment strategy is '${strategy:-RollingUpdate by default}', not Recreate"
arch_done
