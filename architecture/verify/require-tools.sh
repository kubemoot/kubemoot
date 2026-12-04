#!/usr/bin/env bash
# The tools the architecture checks call, checked before any check runs. A fitness function that
# finds its tool missing would report a violation of its rule ("helm could not render the chart"),
# and a missing tool is not an architecture violation: this fails first, with exit 3, naming each
# tool the runner lacks and where the workflow provides it. A runner is never trusted to have a
# tool because the last one did.
# Usage: verify/require-tools.sh   (ARCH_REGENERATE=0 does not need make)
set -uo pipefail

missing=()
need() { command -v "$1" >/dev/null 2>&1 || missing+=("$1 ($2)"); }

# Provided by every runner image: the shell tools the functions are written in.
for t in bash git grep awk sed find sort diff mktemp; do need "${t}" "a base tool of the runner image"; done
# Provided by the workflow, pinned: see .github/workflows/architecture.yaml.
need jq "the runner image (ubuntu-latest, the homelab-runners image)"
need go "the setup-go-cached step"
need helm "the azure/setup-helm step"
if command -v yq >/dev/null 2>&1; then
  # The functions use mikefarah's yq (v4); the Python yq of the same name reads other syntax.
  yq --version 2>&1 | grep -q 'mikefarah' || missing+=("yq (found one that is not mikefarah's yq v4; the workflow installs that one)")
else
  missing+=("yq (the workflow's pinned yq install step)")
fi
if [ "${ARCH_REGENERATE:-1}" = 1 ]; then need make "the runner image"; fi

if [ "${#missing[@]}" -gt 0 ]; then
  echo "TOOLS MISSING: the architecture checks need, and this runner does not have:" >&2
  printf '  %s\n' "${missing[@]}" >&2
  echo "This is not an architecture violation: install the tool (the workflow does it, pinned) and run again." >&2
  exit 3
fi
echo "architecture tools: all present"
