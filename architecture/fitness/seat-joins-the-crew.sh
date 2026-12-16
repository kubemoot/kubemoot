#!/usr/bin/env bash
# Rule: seat-joins-the-crew
# ADL: NEVER [seat-joins-the-crew] a seated recruit is anything but an Agent labeled with the requesting crew, and the recruit code makes no stream, consumer or bucket for it, because a seat shares the crew's bus and hears the crew's discussion
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the recruit's make file and the Recruitment controller files, judged by awk and grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init seat-joins-the-crew "${1:-}"

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

make_path='operator/internal/controller/recruitment_make.go'
make="$(grep -F "./${make_path}:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true)"

# seat-joins-the-crew/nothing-read: with no recruit make file in the tree nothing was checked, and the other cases are not judged.
if [ -z "${make}" ]; then
  arch_fail nothing-read "the tree holds no ${make_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# body_of <function>: the lines of the named function of the make file, up to its closing brace.
body_of() { FN="$1" awk '$0 ~ "^func " ENVIRON["FN"] "\\(" { on = 1 } on { print } on && /^}/ { exit }' <<<"${make}"; }

# seat-joins-the-crew/seat-has-no-crew-label: seatAgent makes the Agent for rec.Spec.Crew, and copyAgent sets the crew label.
if [ "$(body_of seatAgent | grep -c 'rec\.Spec\.Crew' || true)" -eq 0 ]; then
  arch_fail seat-has-no-crew-label "seatAgent in ${make_path} does not make the Agent for the requesting crew, rec.Spec.Crew"
fi
if [ "$(body_of copyAgent | grep -cE 'Labels\[labelCrew\][[:space:]]*=' || true)" -eq 0 ]; then
  arch_fail seat-has-no-crew-label "copyAgent in ${make_path} does not set the crew label on the Agent"
fi

# seat-joins-the-crew/seat-gets-its-own-bus-assets: no stream, consumer or bucket is made by a file of the Recruitment controller.
while IFS= read -r hit; do
  [ -n "${hit}" ] || continue
  arch_fail seat-gets-its-own-bus-assets "${hit%%:*} line $(cut -d: -f2 <<<"${hit}") makes a stream, a consumer or a bucket"
done < <(grep -E '^\./operator/internal/controller/recruitment[a-z_]*\.go:[0-9]+:.*(CreateOrUpdate|Create|Add|Update)(Stream|Consumer|KeyValue)\(' <<<"${code}" || true)
arch_done
