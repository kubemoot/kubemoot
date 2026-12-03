#!/usr/bin/env bash
# Rule: surface-no-silent-removal
# ADL: NEVER [surface-no-silent-removal] a pull request removes an inventoried route, tool, CRD field or chart value unless the inventory changes in the same pull request and a commit says feat!, BREAKING CHANGE or Removes
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init surface-no-silent-removal "${1:-}"
# The inventory is committed: regenerating it must give the committed file, so a removal always shows
# in the diff of architecture/surface/inventory.txt. In a pull request (ARCH_BASE names the base) a
# line leaving the inventory also needs a recorded decision in a commit.
inventory=architecture/surface/inventory.txt
generator="${ARCH_DIR}/fitness/lib/surface-inventory.sh"
if [ ! -s "${inventory}" ]; then
  arch_fail "${inventory} is missing or empty"
else
  now="$(bash "${generator}" "${ROOT}")" || arch_fail "the inventory generator failed"
  if ! diff_out="$(diff <(printf '%s\n' "${now}") "${inventory}")"; then
    arch_fail "the surface differs from ${inventory}; regenerate it with 'bash architecture/fitness/lib/surface-inventory.sh > ${inventory}' (a removal then needs a recorded decision). In the code only: $(grep '^<' <<<"${diff_out}" | head -5 | tr '\t' ' ' | tr '\n' '|') In the inventory only: $(grep '^>' <<<"${diff_out}" | head -10 | tr '\t' ' ' | tr '\n' '|')"
  fi
fi
base="${ARCH_BASE:-}"
if [ -n "${base}" ] && git cat-file -e "${base}:${inventory}" 2>/dev/null; then
  removed="$(comm -23 <(git show "${base}:${inventory}" | LC_ALL=C sort -u) <(LC_ALL=C sort -u "${inventory}" 2>/dev/null))"
  if [ -n "${removed}" ] && ! arch_has_marker "${base}"; then
    while IFS= read -r line; do
      arch_fail "removes the surface item '$(tr '\t' ' ' <<<"${line}")' with no recorded decision: a commit must say feat!, BREAKING CHANGE or a 'Removes:' line"
    done <<<"${removed}"
  fi
fi
arch_done
