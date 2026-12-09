#!/usr/bin/env bash
# Rule: kubectl-download-pinned
# ADL: NEVER [kubectl-download-pinned] a file under .github fetches kubectl from dl.k8s.io through stable.txt, or downloads from dl.k8s.io without a sha256sum check in the same file
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init kubectl-download-pinned "${1:-}"
# Engine: grep. Comment lines never count; a file that names dl.k8s.io must also run sha256sum.
[ -d .github ] || arch_fail ".github does not exist, so nothing can be checked"
while IFS= read -r f; do
  if grep -vE '^[[:space:]]*#' "${f}" | grep -qE 'dl\.k8s\.io/release/stable\.txt'; then
    arch_fail "${f#./} resolves kubectl through dl.k8s.io stable.txt, an unpinned download"
  fi
  if grep -vE '^[[:space:]]*#' "${f}" | grep -qE 'dl\.k8s\.io' && ! grep -vE '^[[:space:]]*#' "${f}" | grep -q 'sha256sum'; then
    arch_fail "${f#./} downloads from dl.k8s.io with no sha256sum check"
  fi
done < <(find .github -type f \( -name '*.yaml' -o -name '*.yml' -o -name '*.sh' \) 2>/dev/null | sed 's#^#./#' | LC_ALL=C sort)
arch_done
