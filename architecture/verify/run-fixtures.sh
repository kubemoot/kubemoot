#!/usr/bin/env bash
# Check 3 of 4: every fitness function fails for the right reason and passes what is allowed.
#
# Each fixtures/<rule>/<tree>/ is a violation of the rule: a tree to use as the repository root, or a setup.sh that
# builds one (a git repository for a rule about a pull request, with its base named in .arch-base). The function must
# exit 1. For a rule of one line it must print a "FAIL [rule]" line. For a rule with cases the tree is named
# <case> or <case>.<variant>, and the function must print "FAIL [rule/case]" for that case and no FAIL line for any
# other case or for the rule alone. For a rule with cases, every healthy/<rule>/<tree>/ (the base and the allowed
# trees) must pass: exit 0 and no FAIL line.
# Usage: verify/run-fixtures.sh [architecture-dir]
set -uo pipefail
dir="$(cd "${1:-$(dirname "${BASH_SOURCE[0]}")/..}" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT
failures=0 violations=0 allowed=0
# shellcheck source=fail-tags.sh
source "$(dirname "${BASH_SOURCE[0]}")/fail-tags.sh"

# The case ids of every rule that has cases, one "rule case" pair per line.
awk -f "${dir}/fitness/lib/adl.awk" "${dir}"/adl/*.adl | awk -F'\t' '$4 ~ /\// { split($4, r, "/"); print r[1], r[2] }' >"${work}/cases"
has_cases() { grep -q "^$1 " "${work}/cases"; }
is_case() { grep -qx "$1 $2" "${work}/cases"; }

# run <rule> <tree-dir> <name>: runs the rule's function on the tree; sets rc (or "setup" when setup.sh failed), out
# (its output) and tags (the FAIL tags it printed, sorted, each followed by a space).
run() {
  local rule="$1" tree="$2" name="$3" root="$2" base=""
  out="${work}/out.log"
  if [ -f "${tree}/setup.sh" ]; then
    root="${work}/${rule}-${name}"
    mkdir -p "${root}"
    if ! bash "${tree}/setup.sh" "${root}" >"${work}/setup.log" 2>&1; then
      echo "FIXTURE ${rule}/${name}: setup.sh failed" >&2; cat "${work}/setup.log" >&2
      failures=$((failures + 1)); rc=setup; return
    fi
    [ ! -f "${root}/.arch-base" ] || base="$(cat "${root}/.arch-base")"
  fi
  ARCH_BASE="${base}" ARCH_REGENERATE=1 bash "${dir}/fitness/${rule}.sh" "${root}" >"${out}" 2>&1
  rc=$?
  tags="$(fail_tags "${out}" | sed 's/.*/[&]/' | tr '\n' ' ')"
}

missed() { # what, why
  echo "MISSED  $1: $2" >&2
  sed 's/^/        /' "${out}" >&2
  failures=$((failures + 1))
}

# expect_fail <rule> <tree-dir>: the tree is a violation, of its own case when the rule has cases.
expect_fail() {
  local rule="$1" tree="$2" name want
  name="$(basename "${tree}")"
  violations=$((violations + 1))
  want="[${rule}]"
  if has_cases "${rule}"; then
    if ! is_case "${rule}" "${name%%.*}"; then
      echo "FIXTURE ${rule}/${name}: not named for a case of ${rule}" >&2; failures=$((failures + 1)); return
    fi
    want="[${rule}/${name%%.*}]"
  fi
  run "${rule}" "${tree}" "${name}"
  [ "${rc}" != setup ] || return
  if [ "${rc}" -ne 1 ] || [[ " ${tags}" != *" ${want} "* ]]; then
    missed "${rule}/${name}" "the function exited ${rc} without ${want} (it must exit 1 and print FAIL ${want})"
  elif has_cases "${rule}" && [ "${tags}" != "${want} " ]; then
    missed "${rule}/${name}" "the function failed ${tags% }, and this tree breaks only ${want}"
  else
    echo "caught  ${rule}/${name}: $(grep -m1 -F "FAIL ${want}" "${out}" | cut -c1-150)"
  fi
}

# expect_pass <rule> <tree-dir>: the tree is allowed, so the function passes it.
expect_pass() {
  local rule="$1" tree="$2" name
  name="$(basename "${tree}")"
  allowed=$((allowed + 1))
  run "${rule}" "${tree}" "${name}"
  [ "${rc}" != setup ] || return
  if [ "${rc}" -ne 0 ] || [ -n "${tags}" ]; then
    missed "${rule}/healthy/${name}" "the function exited ${rc} on a tree it must pass"
  else
    echo "passed  ${rule}/healthy/${name}"
  fi
}

for rule_dir in "${dir}"/fixtures/*/; do
  rule="$(basename "${rule_dir}")"
  for tree in "${rule_dir}"*/; do
    if [ -d "${tree}" ]; then expect_fail "${rule}" "${tree%/}"; fi
  done
done
while read -r rule; do
  for tree in "${dir}/healthy/${rule}"/*/; do
    if [ -d "${tree}" ]; then expect_pass "${rule}" "${tree%/}"; fi
  done
done < <(cut -d' ' -f1 "${work}/cases" | LC_ALL=C sort -u)

if [ "${failures}" -gt 0 ]; then echo "fixtures: ${failures} tree(s) did not get the verdict they must" >&2; exit 1; fi
echo "fixtures: all ${violations} violation fixtures fail their functions for their own reason, and ${allowed} allowed trees pass"
