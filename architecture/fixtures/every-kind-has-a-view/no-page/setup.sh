#!/usr/bin/env bash
# A kind that has neither a list page nor a detail page: the base without the Skill pages.
# The tree is the healthy base plus this one change; a kind's CRD and its pages are several files, so the change is a script.
set -euo pipefail
root="$1"
cp -R "$(dirname "$0")/../../../healthy/every-kind-has-a-view/base/." "${root}/"
rm -f "${root}/dashboard/src/routes/skills/+page.svelte"
rm -f "${root}/dashboard/src/routes/skills/[name]/+page.svelte"
rmdir "${root}/dashboard/src/routes/skills/[name]" 2>/dev/null || true
rmdir "${root}/dashboard/src/routes/skills" 2>/dev/null || true
