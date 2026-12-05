#!/usr/bin/env bash
# Decides whether the Grok Build end to end test (grok-build.sh) can run in this workflow run.
#
# The test needs the liaison's token, a repository secret the steward adds through kubemoot/infra
# (settings as code), never by hand. Until the secret exists the job skips: a notice names the missing
# secret and says the end to end did not run, and the same words go to the step summary so the skip is
# visible on the run page. A skip is not a failure.
#
# Environment: LIAISON_TOKEN (the secret's value, empty when it is not set), GITHUB_OUTPUT and
# GITHUB_STEP_SUMMARY (files, as GitHub Actions provides them; each is optional).
# Writes "run=true" or "run=false" to GITHUB_OUTPUT. Exit status 0 either way.
set -euo pipefail

out="${GITHUB_OUTPUT:-/dev/null}"
summary="${GITHUB_STEP_SUMMARY:-/dev/null}"
if [ -n "${LIAISON_TOKEN:-}" ]; then
    echo "run=true" >>"$out"
    exit 0
fi
msg="The Grok Build end-to-end test did not run: the repository secret GROK_E2E_LIAISON_TOKEN (the crew liaison's bearer token for this test) is not set. The steward adds it through kubemoot/infra."
echo "::notice title=Grok Build end-to-end skipped::${msg}"
printf '### Grok Build end-to-end: skipped\n\n%s\n' "$msg" >>"$summary"
echo "run=false" >>"$out"
