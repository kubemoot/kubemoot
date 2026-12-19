#!/usr/bin/env bash
# A pull request comments a shell case out.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p pkg
printf '#!/usr/bin/env bash\ncheck "keeps" true\ncheck "is parked" true\n' > pkg/test-a.sh
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf '#!/usr/bin/env bash\ncheck "keeps" true\n# check "is parked" true\n' > pkg/test-a.sh
git_commit "fix: tidy the tests"
