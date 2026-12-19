#!/usr/bin/env bash
# A pull request removes a DEFINE BEHAVIOR line and its commit says nothing about it.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
cp -r "$(dirname "$0")/../../../healthy/dashboard-behaviors-tested/base/dashboard" .
mkdir -p architecture/adl
printf 'DEFINE BEHAVIOR whole-card-link AS a click anywhere on a resource card opens its page\nDEFINE BEHAVIOR one-filter-per-page AS each page shows the one filter its scope calls for\n' > architecture/adl/dashboard.adl
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf 'DEFINE BEHAVIOR whole-card-link AS a click anywhere on a resource card opens its page\n' > architecture/adl/dashboard.adl
git_commit "refactor: tidy the dashboard rule"
