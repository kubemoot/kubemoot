#!/usr/bin/env bash
# The healthy tree: the repository's own RAGSource controller, so the real code is what the rule judges. Usage: setup.sh <root>
set -euo pipefail
repo="$(cd "$(dirname "$0")/../../../.." && pwd)"
mkdir -p "$1/operator/internal/controller"
cp "${repo}/operator/internal/controller/ragsource_controller.go" "$1/operator/internal/controller/"
