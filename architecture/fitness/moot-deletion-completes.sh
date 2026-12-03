#!/usr/bin/env bash
# Rule: moot-deletion-completes
# ADL: ASSERT [moot-deletion-completes] a Moot's deletion never waits on its own store: a retiring crew skips promoting its facts, and says so in an event, when its Moot no longer exists or has a deletion timestamp or its namespace is gone or terminating, and decides that before it touches the store; it retries only while the Moot is live
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: a small script (awk over the sources).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init moot-deletion-completes "${1:-}"
dir=operator/internal/controller
ctl="${dir}/crew_controller.go"
cascade="${dir}/crew_cascade.go"
# body <file> <name>: the source of a function, from its signature to its closing brace.
body() { awk -v n="$2" '$0 ~ "^func (\\([^)]*\\) )?" n "\\(" {p=1} p {print} p && /^}/ {exit}' "$1"; }
line_of() { grep -nF -- "$1" <<<"$2" | head -n 1 | cut -d: -f1; }

if [ ! -f "${ctl}" ] || [ ! -f "${cascade}" ]; then
  arch_fail "${ctl} or ${cascade} is missing: nothing says how a crew retires"
else
  del="$(body "${ctl}" handleDeletion)"
  [ -n "${del}" ] || arch_fail "${ctl} has no handleDeletion"
  grep -qF 'retireMemoryUnlessMootEnds(' <<<"${del}" || arch_fail "handleDeletion does not retire through retireMemoryUnlessMootEnds: a crew would wait on a store that is going away"
  grep -qE '\.(retireCrewMemory|Promote)\(' <<<"${del}" && arch_fail "handleDeletion promotes the crew's facts without asking whether its Moot is going"

  skip="$(body "${ctl}" retireMemoryUnlessMootEnds)"
  if [ -z "${skip}" ]; then arch_fail "${ctl} has no retireMemoryUnlessMootEnds"; else
    asked="$(line_of 'mootEnding(' "${skip}")"
    store="$(line_of 'retireCrewMemory(' "${skip}")"
    { [ -n "${asked}" ] && [ -n "${store}" ] && [ "${asked}" -lt "${store}" ]; } ||
      arch_fail "retireMemoryUnlessMootEnds does not ask mootEnding before it touches the store (retireCrewMemory)"
    grep -qF 'MemoryPromotionSkipped' <<<"${skip}" || arch_fail "retireMemoryUnlessMootEnds does not say in an event (MemoryPromotionSkipped) that it skipped"
  fi

  end="$(body "${cascade}" mootEnding)"
  if [ -z "${end}" ]; then arch_fail "${cascade} has no mootEnding: the test of whether the Moot is going"; else
    grep -qE 'moot == nil' <<<"${end}" || arch_fail "mootEnding does not treat a Moot that no longer exists as ending"
    grep -qF 'moot.DeletionTimestamp' <<<"${end}" || arch_fail "mootEnding does not treat a Moot with a deletion timestamp as ending"
    grep -qF 'NamespaceTerminating' <<<"${end}" || arch_fail "mootEnding does not treat a terminating namespace as ending"
    grep -qF 'IsNotFound' <<<"${end}" || arch_fail "mootEnding does not treat a namespace that is gone as ending"
  fi
fi
arch_done
