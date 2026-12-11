#!/usr/bin/env bash
# The healthy tree: the repository's own quickstart/ollama.yaml, so the real manifest is what the rule judges. Usage: setup.sh <root>
set -euo pipefail
repo="$(cd "$(dirname "$0")/../../../.." && pwd)"
mkdir -p "$1/quickstart"
cp "${repo}/quickstart/ollama.yaml" "$1/quickstart/ollama.yaml"
