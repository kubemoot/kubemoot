#!/usr/bin/env bash
# Acceptance check 4, run by hand when a rule changes and never in CI: two fresh generations of one rule's function
# agree. Each function runs on every tree of the rule (fixtures/<rule>/ and healthy/<rule>/), on main, and on the
# repository as it stood after each of the last twenty merges to main. Its verdict on a tree is the set of cases it
# failed ("pass" when none). The two agree when their verdicts match on every tree, so they agree case by case. A
# disagreement is a case nobody wrote down: add its case line and tree to the rule and regenerate both.
#
# Usage: verify/agree.sh <rule> <function-a.sh> <function-b.sh> [ref...]
#   refs default to origin/main and the merge commits of the last twenty pull requests merged to main (gh), or the
#   last twenty merge commits of origin/main when gh cannot answer. ARCH_AGREE_REFS=none checks the rule's trees only.
# Prints a Markdown table of the verdicts; exit 0 = the two agree everywhere, 1 = they disagree, 2 = a usage error.
set -uo pipefail
arch="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
repo="$(cd "${arch}/.." && pwd)"
[ "$#" -ge 3 ] || { sed -n '2,12p' "${BASH_SOURCE[0]}" >&2; exit 2; }
rule="$1" fa="$(cd "$(dirname "$2")" && pwd)/$(basename "$2")" fb="$(cd "$(dirname "$3")" && pwd)/$(basename "$3")"
shift 3
if [ ! -f "${fa}" ] || [ ! -f "${fb}" ]; then echo "agree: both functions must be files" >&2; exit 2; fi
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT
# shellcheck source=fail-tags.sh
source "$(dirname "${BASH_SOURCE[0]}")/fail-tags.sh"

# sandbox <name> <function>: an architecture directory that shares adl/ and fitness/lib/ and holds this function.
sandbox() {
  mkdir -p "${work}/$1/fitness"
  ln -s "${arch}/adl" "${work}/$1/adl"
  ln -s "${arch}/fitness/lib" "${work}/$1/fitness/lib"
  cp "$2" "${work}/$1/fitness/${rule}.sh"
}
sandbox a "${fa}"
sandbox b "${fb}"

refs() {
  if [ "$#" -gt 0 ]; then printf '%s\n' "$@"; return; fi
  [ "${ARCH_AGREE_REFS:-}" != none ] || return 0
  echo origin/main
  gh pr list --state merged --base main --limit 20 --json mergeCommit -q '.[].mergeCommit.oid' 2>/dev/null ||
    git -C "${repo}" log --merges -n 20 --format=%H origin/main
}

# verdict <sandbox> <root>: the cases the function failed on root, sorted and comma separated (the rule's id for a
# failure of the rule as a whole), or pass.
verdict() {
  local rc tags
  ARCH_REGENERATE=0 bash "${work}/$1/fitness/${rule}.sh" "$2" >"${work}/out.log" 2>&1
  rc=$?
  tags="$(fail_tags "${work}/out.log" | sed 's#^[^/]*/##' | paste -sd, -)"
  case "${rc}" in
    0) if [ -z "${tags}" ]; then echo pass; else echo "pass with ${tags}"; fi ;;
    1) echo "${tags:-fail without a case}" ;;
    *) echo "exit ${rc}" ;;
  esac
}

disagree=0 rows=0
row() { # label, root
  local va vb mark=yes
  va="$(verdict a "$2")"
  vb="$(verdict b "$2")"
  [ "${va}" = "${vb}" ] || { mark=NO; disagree=$((disagree + 1)); }
  rows=$((rows + 1))
  echo "| $1 | ${va} | ${vb} | ${mark} |"
}

echo "| tree | generation A | generation B | agree |"
echo "|---|---|---|---|"
for kind in fixtures healthy; do
  for t in "${arch}/${kind}/${rule}"/*/; do
    [ -d "${t}" ] || continue
    root="${t%/}"
    if [ -f "${root}/setup.sh" ]; then
      root="${work}/setup-$(basename "${t}")"; mkdir -p "${root}"; bash "${t}setup.sh" "${root}" >/dev/null 2>&1
    fi
    row "${kind}/$(basename "${t}")" "${root}"
  done
done
while IFS= read -r ref; do
  [ -n "${ref}" ] || continue
  sha="$(git -C "${repo}" rev-parse --short=9 "${ref}" 2>/dev/null)" || { echo "agree: unknown ref ${ref}" >&2; exit 2; }
  root="${work}/tree-${sha}"
  mkdir -p "${root}"
  git -C "${repo}" archive "${sha}" | tar -x -C "${root}"
  label="${sha}"; [ "${ref}" != origin/main ] || label="main (${sha})"
  row "${label}" "${root}"
  rm -rf "${root}"
done < <(refs "$@")

echo
if [ "${disagree}" -gt 0 ]; then echo "agree: the generations disagree on ${disagree} of ${rows} trees" >&2; exit 1; fi
echo "agree: the generations agree on all ${rows} trees"
