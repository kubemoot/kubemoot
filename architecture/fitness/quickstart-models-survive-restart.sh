#!/usr/bin/env bash
# Rule: quickstart-models-survive-restart
# ADL: NEVER [quickstart-models-survive-restart] quickstart/ollama.yaml keeps the model server's models anywhere a restart loses them
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Cases: no-claim wrong-path rolling-update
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

# no-claim: the claim exists, the Deployment uses it as a volume, and no volume of the Deployment is an emptyDir.
claims="$(yq -N 'select(.kind == "PersistentVolumeClaim" and .metadata.name == "ollama-models") | .metadata.name' "${manifest}" 2>/dev/null)"
[ -n "${claims}" ] || arch_fail no-claim "${manifest} holds no PersistentVolumeClaim named ollama-models"
volume="$(deploy '.spec.template.spec.volumes[] | select(.persistentVolumeClaim.claimName == "ollama-models") | .name' | head -n 1)"
[ -n "${volume}" ] || arch_fail no-claim "the Deployment has no volume backed by the claim ollama-models"
[ -z "$(deploy '.spec.template.spec.volumes[] | select(has("emptyDir")) | .name')" ] ||
  arch_fail no-claim "the Deployment has an emptyDir volume, which a restart loses"

# wrong-path: the container mounts that volume at /root/.ollama (a Deployment with no such volume is the no-claim case).
mount="$(deploy ".spec.template.spec.containers[].volumeMounts[] | select(.name == \"${volume:-none}\") | .mountPath" | head -n 1)"
[ -z "${volume}" ] || [ "${mount}" = /root/.ollama ] || arch_fail wrong-path "the container mounts the models volume at '${mount}', not at /root/.ollama"

# rolling-update: the Deployment strategy is Recreate.
strategy="$(deploy '.spec.strategy.type' | head -n 1)"
[ "${strategy}" = Recreate ] || arch_fail rolling-update "the Deployment strategy is '${strategy:-RollingUpdate by default}', not Recreate"
arch_done
