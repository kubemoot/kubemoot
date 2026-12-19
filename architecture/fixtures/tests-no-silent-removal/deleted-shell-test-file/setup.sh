#!/usr/bin/env bash
# A pull request deletes a shell test file and its commit says nothing about it.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p chart
printf '#!/usr/bin/env bash\ncheck "renders the service" true\ncheck "keeps the policy" true\n' > chart/test-render.sh
git_commit "chore: base"
git rev-parse HEAD > .arch-base
git rm -q chart/test-render.sh
git_commit "refactor: simplify the chart"
