#!/usr/bin/env bash
# The healthy tree: the repository's own controllers, so the real code is what the rule judges. Usage: setup.sh <root>
set -euo pipefail
repo="$(cd "$(dirname "$0")/../../../.." && pwd)"
mkdir -p "$1/operator/internal/controller"
for f in ragsource_controller.go embeddingmodel_controller.go; do
  cp "${repo}/operator/internal/controller/${f}" "$1/operator/internal/controller/"
done
