#!/usr/bin/env bash
# Rule: recruit-tools-within-crew
# ADL: NEVER [recruit-tools-within-crew] a recruit holds a tool or tool server its crew does not hold, because both kinds of request are admitted only after the tool check
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the recruit admission file, judged by awk and grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init recruit-tools-within-crew "${1:-}"

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

admission_path='operator/internal/controller/moot_recruit_admission.go'
admission="$(grep -F "./${admission_path}:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true)"

# recruit-tools-within-crew/nothing-read: with no recruit admission file in the tree nothing was checked, and the other cases are not judged.
if [ -z "${admission}" ]; then
  arch_fail nothing-read "the tree holds no ${admission_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# list_of <var>: the entries of the slice literal assigned to the variable, up to its closing brace.
list_of() { VAR="$1" awk '$0 ~ "^var " ENVIRON["VAR"] " " { on = 1; next } on && /^}/ { exit } on { print }' <<<"${admission}"; }

# lists <var> <check>: succeeds when the slice literal names the check as an entry (counted, never piped into a quiet grep).
lists() { [ "$(list_of "$1" | grep -cE "^[[:space:]]*$2,[[:space:]]*$" || true)" -gt 0 ]; }

# recruit-tools-within-crew/seat-skips-the-tool-check
if ! lists seatChecks checkToolsWithinCrew; then
  arch_fail seat-skips-the-tool-check "seatChecks in ${admission_path} does not include checkToolsWithinCrew"
fi

# recruit-tools-within-crew/subcrew-skips-the-tool-check
if ! lists subcrewChecks checkToolsWithinParent; then
  arch_fail subcrew-skips-the-tool-check "subcrewChecks in ${admission_path} does not include checkToolsWithinParent"
fi
arch_done
