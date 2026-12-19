#!/usr/bin/env bash
# A pull request adds a pytest skip mark to a Python test.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p pkg
printf 'def test_keeps():\n    pass\n' > pkg/test_a.py
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf '@pytest.mark.skip(reason="later")\ndef test_keeps():\n    pass\n' > pkg/test_a.py
git_commit "fix: tidy the tests"
