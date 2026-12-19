#!/usr/bin/env bash
# The healthy base: a pull request adds a shell case and a note, and removes nothing.
set -euo pipefail
source "$(dirname "$0")/../../../fixtures/git-helper.sh"
git_init "$1"
mkdir -p chart
printf '#!/usr/bin/env bash\ncheck "renders the service" true\ncheck "keeps the policy" true\n' > chart/test-render.sh
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf 'check "renders the volume" true\n' >> chart/test-render.sh
git_commit "feat: test the volume"
