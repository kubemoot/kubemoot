#!/usr/bin/env bash
# Code outside the setup files applies a fixture.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
printf 'package controller\n\nfunc sneaky() error { return applyFixture(ctx, c, "kube-system", m) }\n' > internal/controller/crewfitness_sneaky.go
