#!/usr/bin/env bash
# A pull request adds Disabled to a Java test.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p pkg
printf 'class ATest {\n  @Test\n  void keeps() {}\n}\n' > pkg/ATest.java
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf 'class ATest {\n  @Test\n  @Disabled\n  void keeps() {}\n}\n' > pkg/ATest.java
git_commit "fix: tidy the tests"
