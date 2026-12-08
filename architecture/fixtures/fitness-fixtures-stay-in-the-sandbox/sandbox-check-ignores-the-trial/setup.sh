#!/usr/bin/env bash
# The sandbox check does not look at the trial's label.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i 's| \&\&$||; /labelFitnessTrial\] == cf.Name/d' internal/controller/fitness_setup.go
