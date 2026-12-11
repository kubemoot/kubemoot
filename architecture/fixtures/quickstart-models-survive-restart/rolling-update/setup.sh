#!/usr/bin/env bash
# The strategy is RollingUpdate.
set -euo pipefail
bash "$(dirname "$0")/../../../healthy/quickstart-models-survive-restart/base/setup.sh" "$1"
f="$1/quickstart/ollama.yaml"
sed -i 's/type: Recreate.*/type: RollingUpdate/' "$f"
