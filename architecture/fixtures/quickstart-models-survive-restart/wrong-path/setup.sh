#!/usr/bin/env bash
# The volume is mounted at /models, not at /root/.ollama.
set -euo pipefail
bash "$(dirname "$0")/../../../healthy/quickstart-models-survive-restart/base/setup.sh" "$1"
f="$1/quickstart/ollama.yaml"
sed -i 's#mountPath: /root/.ollama.*#mountPath: /models#' "$f"
