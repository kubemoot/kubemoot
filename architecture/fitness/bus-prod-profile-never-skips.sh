#!/usr/bin/env bash
# Rule: bus-prod-profile-never-skips
# ADL: NEVER [bus-prod-profile-never-skips] a test that runs under the production NATS profile skips on a permission violation or for any reason of its own; it fails
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init bus-prod-profile-never-skips "${1:-}"
files="$(grep -rIl --include='*_test.go' --exclude-dir=node_modules --exclude-dir=.git --exclude-dir=architecture -e 'operator/pkg/prodbus' . 2>/dev/null | sort)"
[ -n "${files}" ] || arch_fail "no test runs under the production NATS profile (operator/pkg/prodbus has no caller)"
while IFS= read -r f; do
  [ -n "${f}" ] || continue
  grep -nE '\.Skip(f|Now)?\(' "${f}" | while IFS= read -r l; do echo "${f}:${l}"; done
done <<<"${files}" >"${TMPDIR:-/tmp}/skips.$$"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "a production-profile test skips instead of failing: ${line}"
done <"${TMPDIR:-/tmp}/skips.$$"
rm -f "${TMPDIR:-/tmp}/skips.$$"
arch_done
