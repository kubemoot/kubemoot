#!/usr/bin/env bash
# A route exists that the committed inventory does not list.
set -euo pipefail
mkdir -p "$1/architecture/surface" "$1/dashboard/src/routes/api/a"
echo "export const GET = () => new Response('');" > "$1/dashboard/src/routes/api/a/+server.ts"
: > "$1/architecture/surface/inventory.txt"
echo "stale" > "$1/architecture/surface/inventory.txt"
