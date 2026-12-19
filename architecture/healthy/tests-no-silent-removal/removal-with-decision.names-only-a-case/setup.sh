#!/usr/bin/env bash
# A shell case is removed from a file that stays and the commit names only that case.
set -euo pipefail
source "$(dirname "$0")/../../../fixtures/git-helper.sh"
git_init "$1"
mkdir -p pkg
printf '#!/usr/bin/env bash\ncheck "keeps" true\ncheck "is parked" true\n' > pkg/test-a.sh
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf '#!/usr/bin/env bash\ncheck "keeps" true\n' > pkg/test-a.sh
git_commit "fix: drop the is parked case"
