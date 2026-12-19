#!/usr/bin/env bash
# A shell test file is renamed: the file goes and every case name comes back under the new file.
set -euo pipefail
source "$(dirname "$0")/../../../fixtures/git-helper.sh"
git_init "$1"
mkdir -p chart
printf '#!/usr/bin/env bash\ncheck "renders the service" true\ncheck "keeps the policy" true\n' > chart/test-render.sh
git_commit "chore: base"
git rev-parse HEAD > .arch-base
git mv chart/test-render.sh chart/test-rendering.sh
git_commit "refactor: rename the chart test"
