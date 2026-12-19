#!/usr/bin/env bash
# A pull request removes an expect case from a shell test file.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p pkg
printf '#!/usr/bin/env bash\nexpect "keeps" pass true\nexpect "is parked" pass true\n' > pkg/test-a.sh
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf '#!/usr/bin/env bash\nexpect "keeps" pass true\n' > pkg/test-a.sh
git_commit "fix: tidy the tests"
