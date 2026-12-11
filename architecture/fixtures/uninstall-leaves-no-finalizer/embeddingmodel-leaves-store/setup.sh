#!/usr/bin/env bash
# handleDeletion no longer holds the EmbeddingModel while the vector store Secret is there: the wait block is removed.
set -euo pipefail
bash "$(dirname "$0")/../../../healthy/uninstall-leaves-no-finalizer/base/setup.sh" "$1"
f="$1/operator/internal/controller/embeddingmodel_controller.go"
sed -i '/^\tif !released {$/,/^\t}$/d' "$f"
