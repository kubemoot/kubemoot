#!/usr/bin/env bash
# Fails, naming each module, when a go.mod or go.sum in the tree is not tidy (`go mod tidy -diff`).
# scripts/verify.sh checks a Go module only when the push touches it, so a change in one module that
# leaves another module's go.sum stale went unseen. This runs on every module of the tree.
# Usage: scripts/check-go-tidy.sh [ROOT]    ROOT defaults to the repository root.
#        GO names the go binary (default: go).
# Exit: 0 every module is tidy, 1 a module is not tidy (each is named), 2 go is missing.
# Skipped: the architecture directory (its fixtures hold sample modules), node_modules, vendor, .git.
set -uo pipefail

root="${1:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
go_bin="${GO:-go}"

if ! command -v "${go_bin}" >/dev/null 2>&1; then
  echo "check-go-tidy: ${go_bin} is not installed or not on PATH" >&2
  exit 2
fi

drifted=()
checked=0
while IFS= read -r gomod; do
  dir="$(dirname "${gomod}")"
  checked=$((checked + 1))
  if ! (cd "${dir}" && "${go_bin}" mod tidy -diff >/dev/null 2>&1); then
    drifted+=("${dir#"${root}"/}")
  fi
done < <(find "${root}" \( -name architecture -o -name node_modules -o -name vendor -o -name .git \) -prune -o -name go.mod -print | LC_ALL=C sort)

if [ "${#drifted[@]}" -gt 0 ]; then
  for module in "${drifted[@]}"; do
    echo "check-go-tidy: ${module} is not tidy: run go mod tidy in it" >&2
  done
  exit 1
fi
echo "check-go-tidy: ${checked} Go modules are tidy"
