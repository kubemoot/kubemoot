#!/usr/bin/env bash
# Rule: pool-limits-never-stop-crews
# ADL: NEVER [pool-limits-never-stop-crews] the code of a Moot's pool, limits and budget stops, deletes, scales or suspends a crew, an agent or a Deployment that already runs, because a limit is passed or lowered, so a limit only decides what may form next
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code (comments already dropped) over the three pool files, judged by grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init pool-limits-never-stop-crews "${1:-}"

pool_paths='operator/internal/controller/moot_pool.go operator/internal/controller/moot_pool_status.go operator/internal/controller/moot_budget.go'

# pool_lines <regex>: the production lines of the pool files that match the regex, comments dropped.
pool_lines() {
  local p out="" part
  for p in ${pool_paths}; do
    part="$(grep -F "./${p}:" <<<"${code}" || true)"
    [ -z "${part}" ] || out="${out}${part}"$'\n'
  done
  grep -iE -e "$1" <<<"${out}" || true
}

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi
if ! grep -qF './operator/internal/controller/moot_pool.go:' <<<"${code}"; then
  arch_fail "operator/internal/controller/moot_pool.go is not in the tree, so the pool code cannot be checked"
fi

# deletes-a-workload: a pool file calls Delete on a client, or deletes a Crew, an Agent or a Deployment.
# DeleteLimits and DeleteUsed on the meter are the budget bucket's keys, not a client Delete.
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail deletes-a-workload "a pool file deletes: ${line}"
done <<<"$(pool_lines '\.(Delete|DeleteAllOf)\(|delete(Crew|Agent|Deployment)[A-Za-z]*\(')"

# scales-or-suspends: a pool file assigns Replicas, a Suspend flag or a retirement.
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail scales-or-suspends "a pool file scales, suspends or retires: ${line}"
done <<<"$(pool_lines '(Replicas|Suspend)[[:space:]]*(:=|=|:)[^=]|\.Scale\(|retire|retirement')"
arch_done
