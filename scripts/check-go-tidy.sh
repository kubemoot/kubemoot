#!/usr/bin/env bash
# Fails, naming each module, when a go.mod or go.sum in the tree is not tidy (`go mod tidy -diff`).
# scripts/verify.sh checks a Go module only when the push touches it, so a change in one module that
# leaves another module's go.sum stale went unseen. This runs on every module of the tree.
# Usage: scripts/check-go-tidy.sh [ROOT]    ROOT defaults to the repository root.
#        GO names the go binary (default: go).
# A module is not tidy when go prints a diff. When go fails without one (an offline module cache, an old Go) the
# module could not be checked, which is reported as such and is never read as drift.
# Exit: 0 every module is tidy, 1 a module is not tidy (each is named), 2 go is missing or a module could not be checked.
# Skipped: the architecture directory (its fixtures hold sample modules), node_modules, vendor, .git.
set -uo pipefail

root="${1:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
go_bin="${GO:-go}"

if ! command -v "${go_bin}" >/dev/null 2>&1; then
  echo "check-go-tidy: ${go_bin} is not installed or not on PATH" >&2
  exit 2
fi

drifted=()
unchecked=()
checked=0
errfile="$(mktemp)"
trap 'rm -f "${errfile}"' EXIT

# check_module <dir>: runs go mod tidy -diff there and sorts a failure into drifted (a diff on stdout) or unchecked (none).
check_module() {
  local dir="$1" diff
  if diff="$(cd "${dir}" && "${go_bin}" mod tidy -diff 2>"${errfile}")"; then return 0; fi
  if [ -n "${diff}" ]; then
    drifted+=("${dir#"${root}"/}")
  else
    unchecked+=("${dir#"${root}"/}: $(head -n 1 "${errfile}")")
  fi
}

while IFS= read -r gomod; do
  dir="$(dirname "${gomod}")"
  checked=$((checked + 1))
  check_module "${dir}"
done < <(find "${root}" \( -name architecture -o -name node_modules -o -name vendor -o -name .git \) -prune -o -name go.mod -print | LC_ALL=C sort)

for module in "${drifted[@]}"; do
  echo "check-go-tidy: ${module} is not tidy: run go mod tidy in it" >&2
done
for module in "${unchecked[@]}"; do
  echo "check-go-tidy: could not check ${module}" >&2
done
if [ "${#unchecked[@]}" -gt 0 ]; then exit 2; fi
if [ "${#drifted[@]}" -gt 0 ]; then exit 1; fi
echo "check-go-tidy: ${checked} Go modules are tidy"
