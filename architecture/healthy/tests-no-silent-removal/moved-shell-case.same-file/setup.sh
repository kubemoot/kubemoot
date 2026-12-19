#!/usr/bin/env bash
# A shell case is reordered inside its file: the name is added again, so nothing is removed.
set -euo pipefail
source "$(dirname "$0")/../../../fixtures/git-helper.sh"
git_init "$1"
mkdir -p chart
printf '#!/usr/bin/env bash\ncheck "renders the service" true\ncheck "keeps the policy" true\n' > chart/test-render.sh
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf '#!/usr/bin/env bash\ncheck "keeps the policy" true\ncheck "renders the service" true\n' > chart/test-render.sh
git_commit "refactor: reorder the cases"
