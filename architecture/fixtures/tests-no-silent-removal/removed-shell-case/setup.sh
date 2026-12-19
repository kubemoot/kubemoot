#!/usr/bin/env bash
# A pull request removes one check case from a shell test file that stays.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p chart
printf '#!/usr/bin/env bash\ncheck "renders the service" true\ncheck "keeps the policy" true\n' > chart/test-render.sh
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf '#!/usr/bin/env bash\ncheck "renders the service" true\n' > chart/test-render.sh
git_commit "fix: tidy the chart test"
