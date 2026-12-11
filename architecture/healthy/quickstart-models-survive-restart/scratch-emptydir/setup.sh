#!/usr/bin/env bash
# An emptyDir for scratch space at /tmp, besides the models volume: allowed.
set -euo pipefail
bash "$(dirname "$0")/../base/setup.sh" "$1"
f="$1/quickstart/ollama.yaml"
yq -i '(select(.kind == "Deployment") | .spec.template.spec.volumes) += [{"name": "tmp", "emptyDir": {}}] | (select(.kind == "Deployment") | .spec.template.spec.containers[0].volumeMounts) += [{"name": "tmp", "mountPath": "/tmp"}]' "$f"
