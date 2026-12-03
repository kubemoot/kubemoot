#!/usr/bin/env bash
# The base has two routes. The pull request deletes one and updates the inventory to match, with a
# commit that records no decision.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
generator="$(cd "$(dirname "$0")/../../../fitness/lib" && pwd)/surface-inventory.sh"
git_init "$1"
mkdir -p architecture/surface dashboard/src/routes/api/a dashboard/src/routes/api/b
echo "export const GET = () => new Response('');" | tee dashboard/src/routes/api/a/+server.ts dashboard/src/routes/api/b/+server.ts >/dev/null
bash "${generator}" . > architecture/surface/inventory.txt
git_commit "chore: base"
git rev-parse HEAD > .arch-base
rm -r dashboard/src/routes/api/b
bash "${generator}" . > architecture/surface/inventory.txt
git_commit "refactor: tidy the dashboard routes"
