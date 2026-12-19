#!/usr/bin/env bash
# A pull request comments a Python test out.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p pkg
printf 'def test_keeps():\n    pass\n\ndef test_parked():\n    pass\n' > pkg/test_a.py
git_commit "chore: base"
git rev-parse HEAD > .arch-base
printf 'def test_keeps():\n    pass\n\n# def test_parked():\n#     pass\n' > pkg/test_a.py
git_commit "fix: tidy the tests"
