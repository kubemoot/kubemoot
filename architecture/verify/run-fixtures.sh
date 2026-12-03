#!/usr/bin/env bash
# Check 3 of 4: every fitness function is proven to fire. Each fixtures/<rule>/<case>/ is a violation of
# the rule: a tree to use as the repository root, or a setup.sh that builds one (a git repository for a
# rule about a pull request, with its base named in .arch-base). The function must FAIL on it, exit 1
# with a "FAIL [rule]" line. A function that passes its own violation fails the build.
# Usage: verify/run-fixtures.sh [architecture-dir]
set -uo pipefail
dir="$(cd "${1:-$(dirname "${BASH_SOURCE[0]}")/..}" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT
failures=0 cases=0

for rule_dir in "${dir}"/fixtures/*/; do
  rule="$(basename "${rule_dir}")"
  for case_dir in "${rule_dir}"*/; do
    [ -d "${case_dir}" ] || continue
    name="$(basename "${case_dir}")"
    cases=$((cases + 1))
    root="${case_dir}"
    base=""
    if [ -f "${case_dir}setup.sh" ]; then
      root="${work}/${rule}-${name}"
      mkdir -p "${root}"
      if ! bash "${case_dir}setup.sh" "${root}" >"${work}/setup.log" 2>&1; then
        echo "FIXTURE ${rule}/${name}: setup.sh failed" >&2; cat "${work}/setup.log" >&2; failures=$((failures + 1)); continue
      fi
      [ ! -f "${root}/.arch-base" ] || base="$(cat "${root}/.arch-base")"
    fi
    out="${work}/out.log"
    ARCH_BASE="${base}" ARCH_REGENERATE=1 bash "${dir}/fitness/${rule}.sh" "${root}" >"${out}" 2>&1
    rc=$?
    if [ "${rc}" -eq 1 ] && grep -q "^FAIL \[${rule}\]" "${out}"; then
      echo "caught  ${rule}/${name}: $(grep -m1 "^FAIL \[${rule}\]" "${out}" | cut -c1-150)"
    else
      echo "MISSED  ${rule}/${name}: the function exited ${rc} on its own violation (it must exit 1 and print a FAIL line)" >&2
      sed 's/^/        /' "${out}" >&2
      failures=$((failures + 1))
    fi
  done
done

if [ "${failures}" -gt 0 ]; then echo "fixtures: ${failures} function(s) did not fire on a violation" >&2; exit 1; fi
echo "fixtures: all ${cases} violation fixtures fail their functions"
