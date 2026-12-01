#!/usr/bin/env bash
# Print an ID token for alice or bob from the reference Dex, by the password grant.
# Usage: token.sh alice|bob [door|other]
#   door   a token for the door's client: the door accepts it (default)
#   other  a token for another client of the same Dex: the door refuses it
# Environment: IDENTITY_STATE_DIR (from install-dex.sh), DEX_FORWARD_PORT (a port-forward of the
# Dex Service that is already running; without it one is started and stopped here).
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib.sh
source "$HERE/lib.sh"

user="${1:-}" audience="${2:-door}"
case "$user" in alice | bob) ;; *) echo "usage: token.sh alice|bob [door|other]" >&2; exit 64 ;; esac
case "$audience" in door | other) ;; *) echo "usage: token.sh alice|bob [door|other]" >&2; exit 64 ;; esac
state="${IDENTITY_STATE_DIR:?set IDENTITY_STATE_DIR to the directory install-dex.sh printed}"
identity_need curl; identity_need jq; identity_need openssl

client="$DOOR_CLIENT" secret_file="$state/door-client.secret"
if [ "$audience" = other ]; then client="$OTHER_CLIENT" secret_file="$state/other-client.secret"; fi

port="${DEX_FORWARD_PORT:-}"
if [ -z "$port" ]; then
  identity_need kubectl
  port=15556
  kubectl -n "$DEX_NAMESPACE" port-forward svc/dex "$port:5556" >/dev/null 2>&1 &
  forward=$!
  trap 'kill "$forward" 2>/dev/null || true' EXIT
  # Ready when the forward answers, not after a fixed wait; the deadline only stops a forward that never works.
  deadline=$(( $(date +%s) + 60 ))
  until curl -s --cacert "$state/ca.crt" --resolve "dex.${DEX_NAMESPACE}.svc:${port}:127.0.0.1" \
    "https://dex.${DEX_NAMESPACE}.svc:${port}/dex/.well-known/openid-configuration" >/dev/null 2>&1; do
    kill -0 "$forward" 2>/dev/null || { echo "token: the port-forward to Dex stopped" >&2; exit 1; }
    [ "$(date +%s)" -lt "$deadline" ] || { echo "token: Dex did not answer through the port-forward" >&2; exit 1; }
  done
fi
password_grant "$port" "$state/ca.crt" "$client" "$(cat "$secret_file")" "${user}@example.org" "$(cat "$state/$user.password")"
