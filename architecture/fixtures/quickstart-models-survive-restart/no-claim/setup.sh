#!/usr/bin/env bash
# The Deployment's volume names another claim than ollama-models.
set -euo pipefail
bash "$(dirname "$0")/../../../healthy/quickstart-models-survive-restart/base/setup.sh" "$1"
f="$1/quickstart/ollama.yaml"
sed -i 's/claimName: ollama-models/claimName: other-models/' "$f"
