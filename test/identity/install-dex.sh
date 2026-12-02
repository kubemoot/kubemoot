#!/usr/bin/env bash
# Install the reference identity provider (Dex) on the cluster kubectl points at, for tests and
# for trying the door's OIDC settings on kind.
#
# Kubemoot ships no identity provider; this is a reference, not part of an install. It makes a
# throwaway certificate authority and the passwords and client secrets for this run, writes them
# to STATE_DIR (mode 0700, never committed), and creates the Secrets Dex mounts. Dex serves HTTPS
# at https://dex.dex.svc:5556/dex with two users, alice and bob.
#
# Usage: install-dex.sh
# Environment:
#   IDENTITY_STATE_DIR  where the generated files go (default: a new directory under $TMPDIR)
#   ID_TOKEN_TTL        how long an ID token lives (default 24h; the two-person test uses 20s)
#   DEX_NAMESPACE       namespace (default dex)
# Needs: kubectl, openssl, htpasswd (apache2-utils) or python3 with bcrypt.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib.sh
source "$HERE/lib.sh"

identity_need kubectl
identity_need openssl
state="${IDENTITY_STATE_DIR:-$(mktemp -d)}"
mkdir -p "$state"
chmod 700 "$state"

make_ca "$state"
make_server_cert "$state"
for who in alice bob; do
  random_secret >"$state/$who.password"
done
random_secret >"$state/door-client.secret"
random_secret >"$state/other-client.secret"
random_secret >"$state/pilot-client.secret"
chmod 600 "$state"/*.password "$state"/*.secret "$state"/*.key

render_dex_config "$HERE/dex-config.yaml.tmpl" \
  "$(bcrypt_hash "$(cat "$state/alice.password")")" "$(bcrypt_hash "$(cat "$state/bob.password")")" \
  "${ID_TOKEN_TTL:-24h}" >"$state/config.yaml"
chmod 600 "$state/config.yaml"

kubectl apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Namespace
metadata:
  name: ${DEX_NAMESPACE}
YAML
kubectl -n "$DEX_NAMESPACE" create secret generic dex-config --from-file=config.yaml="$state/config.yaml" \
  --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl -n "$DEX_NAMESPACE" create secret tls dex-tls --cert="$state/tls.crt" --key="$state/tls.key" \
  --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl -n "$DEX_NAMESPACE" create secret generic dex-env \
  --from-file=DOOR_CLIENT_SECRET="$state/door-client.secret" \
  --from-file=OTHER_CLIENT_SECRET="$state/other-client.secret" \
  --from-file=PILOT_CLIENT_SECRET="$state/pilot-client.secret" \
  --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl apply -f "$HERE/dex.yaml" >/dev/null
# A changed Secret does not restart a running Dex; a rerun must pick up the new one.
kubectl -n "$DEX_NAMESPACE" rollout restart deployment/dex >/dev/null
kubectl -n "$DEX_NAMESPACE" rollout status deployment/dex --timeout=300s

cat <<MSG

Dex is running at ${DEX_ISSUER}
Generated files (certificate authority, passwords, client secrets): ${state}

Get an ID token for alice (the same for bob):
  IDENTITY_STATE_DIR=${state} ${HERE}/token.sh alice

The Homelab Pilot web server's client: id ${PILOT_CLIENT}, redirect URI ${PILOT_REDIRECT_URI}
(set PILOT_REDIRECT_URI before installing to list another), secret in ${state}/pilot-client.secret

Name it in the namespace's Moot (the door trusts Dex's certificate through caBundle):
  spec.door.access:
    oidc:
      issuerURL: ${DEX_ISSUER}
      audience: ${DOOR_CLIENT}
      usernameClaim: sub
      caBundle: |
$(sed 's/^/        /' "$state/ca.crt")
    hashKeySecretRef: {name: door-hash-key}
MSG
