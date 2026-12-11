#!/usr/bin/env bash
# The claim exists, but the volume mounted at /root/.ollama is an emptyDir.
set -euo pipefail
bash "$(dirname "$0")/../../../healthy/quickstart-models-survive-restart/base/setup.sh" "$1"
f="$1/quickstart/ollama.yaml"
sed -z -i 's/persistentVolumeClaim:\n *claimName: ollama-models/emptyDir: {}/' "$f"
