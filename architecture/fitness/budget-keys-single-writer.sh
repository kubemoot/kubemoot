#!/usr/bin/env bash
# Rule: budget-keys-single-writer
# ADL: NEVER [budget-keys-single-writer] a key of the kubemoot_moot_budget bucket is written by anyone but its one writer: the operator writes the limits key of a namespace, the placement service writes its used key by compare and set, and nothing else writes either; removing a key when its Moot is deleted is not writing it
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the operator and the placement service, judged by awk and grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init budget-keys-single-writer "${1:-}"

store_path='placement-service/src/main/java/ai/kubemoot/placement/NatsBudgetStore.java'
placement_dir='placement-service/src/main/java/ai/kubemoot/placement/'

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# file_text <path>: the production lines of one file with the path and line number cut off.
file_text() { grep -F "./$1:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true; }

# under <dir>: the evidence lines of every file below a directory of the tree.
under() { grep -F "./$1" <<<"${code}" || true; }

# key_names <evidence> <key-regex>: the names a line assigns from the key, one per line.
key_names() {
  sed -E 's/^[^:]+:[0-9]+://' <<<"$1" | grep -E "$2" \
    | sed -nE 's/^[[:space:]]*(final[[:space:]]+)?(String[[:space:]]+)?([A-Za-z_][A-Za-z0-9_]*)[[:space:]]*(:=|=)[^=].*/\3/p' || true
}

# writes_key <evidence> <write-regex> <key-regex>: the lines that call a write with the key or a name made from it.
writes_key() {
  local names pattern
  names="$(key_names "$1" "$3" | paste -sd'|' -)"
  pattern="$3"
  [ -z "${names}" ] || pattern="${pattern}|\\(([[:space:]]*)(${names})[[:space:]]*[,)]"
  grep -E "$2" <<<"$1" | grep -E "${pattern}" || true
}

store="$(file_text "${store_path}")"

# budget-keys-single-writer/nothing-read: with no placement budget store in the tree nothing was checked, and the other cases are not judged.
if [ -z "${store}" ]; then
  arch_fail nothing-read "the tree holds no ${store_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# budget-keys-single-writer/operator-writes-used: operator code puts, creates or updates no key made by MootBudgetUsedKey.
# budget-keys-single-writer/operator-deletes-used: deleting that key (DeleteUsed) is allowed and is not judged.
operator="$(under 'operator/')"
hit="$(writes_key "${operator}" '\.(Put|PutString|Create|Update)\(' 'MootBudgetUsedKey' | head -n 1)"
if [ -n "${hit}" ]; then
  arch_fail operator-writes-used "operator code writes the used key: ${hit}"
fi

# budget-keys-single-writer/placement-writes-limits: placement service code writes no key that ends in .limits.
placement="$(under "${placement_dir}")"
hit="$(writes_key "${placement}" '\.(create|update|put|putString)\(' 'LIMITS_KEY|\.limits' | head -n 1)"
if [ -n "${hit}" ]; then
  arch_fail placement-writes-limits "placement service code writes a limits key: ${hit}"
fi

# budget-keys-single-writer/used-written-without-compare: the store writes only by a create, or an update that names the revision it read.
bare="$(grep -E '\bkv\.(put|putString|putAsync)[A-Za-z]*\(' <<<"${store}" | head -n 1 || true)"
if [ -n "${bare}" ]; then
  arch_fail used-written-without-compare "${store_path} writes without comparing: ${bare}"
fi
while IFS= read -r line; do
  [ -n "${line}" ] || continue
  if [ "$(tr -cd ',' <<<"${line}" | wc -c)" -lt 2 ]; then
    arch_fail used-written-without-compare "${store_path} updates without the revision it read: ${line}"
  fi
done < <(grep -E '\bkv\.update\(' <<<"${store}" || true)
arch_done
