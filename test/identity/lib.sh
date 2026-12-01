#!/usr/bin/env bash
# Helpers for the reference identity provider and the two-person test. Sourced, never run.
# Everything here is plain functions so a short shell test can call each one.

# Names the Dex configuration, the door's Crew settings and the scripts agree on.
DEX_NAMESPACE="${DEX_NAMESPACE:-dex}"
DEX_ISSUER="${DEX_ISSUER:-https://dex.${DEX_NAMESPACE}.svc:5556/dex}"
DOOR_CLIENT="${DOOR_CLIENT:-kubemoot-door}"
OTHER_CLIENT="${OTHER_CLIENT:-other-application}"
KMCTL_CLIENT="${KMCTL_CLIENT:-kmctl}"
CREWFORGE_CLIENT="${CREWFORGE_CLIENT:-crewforge}"
# The Homelab Pilot web server signs people in as a confidential client with one exact redirect URI.
# The default is the URL of its development server (the address its chart's publicUrl plus /auth/callback).
PILOT_CLIENT="${PILOT_CLIENT:-homelab-pilot}"
PILOT_REDIRECT_URI="${PILOT_REDIRECT_URI:-http://localhost:3000/pilot/auth/callback}"

identity_need() {
  command -v "$1" >/dev/null 2>&1 || { echo "identity: missing tool: $1" >&2; return 2; }
}

# random_secret: 24 random bytes as URL-safe text. A test installation makes its own, so no
# secret is committed.
random_secret() {
  openssl rand -base64 24 | tr '+/' '-_' | tr -d '=\n'
}

# bcrypt_hash PASSWORD: the bcrypt hash Dex reads, with the $2a$ prefix it documents.
# htpasswd (apache2-utils) is the one tool used; python3 with the bcrypt module is the fallback.
bcrypt_hash() {
  local pw="$1" out
  if command -v htpasswd >/dev/null 2>&1; then
    out="$(htpasswd -bnBC 10 '' "$pw" | tr -d ':\n')"
  elif python3 -c 'import bcrypt' >/dev/null 2>&1; then
    out="$(PW="$pw" python3 -c 'import os, bcrypt; print(bcrypt.hashpw(os.environ["PW"].encode(), bcrypt.gensalt(10)).decode(), end="")')"
  else
    echo "identity: need htpasswd (apt install apache2-utils) or python3 with the bcrypt module" >&2
    return 2
  fi
  printf '%s' "${out/\$2y\$/\$2a\$}"
}

# make_ca DIR: a throwaway certificate authority (ca.crt, ca.key) for this test installation.
make_ca() {
  local dir="$1"
  openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=kubemoot-identity-test-ca" \
    -keyout "$dir/ca.key" -out "$dir/ca.crt" >/dev/null 2>&1
}

# make_server_cert DIR: tls.crt and tls.key for the Dex Service names, signed by DIR/ca.*.
make_server_cert() {
  local dir="$1" ns="${DEX_NAMESPACE}"
  openssl req -newkey rsa:2048 -nodes -subj "/CN=dex.${ns}.svc" \
    -keyout "$dir/tls.key" -out "$dir/tls.csr" >/dev/null 2>&1
  printf 'subjectAltName=DNS:dex.%s.svc,DNS:dex.%s.svc.cluster.local,DNS:localhost\nextendedKeyUsage=serverAuth\n' "$ns" "$ns" >"$dir/san.ext"
  openssl x509 -req -in "$dir/tls.csr" -CA "$dir/ca.crt" -CAkey "$dir/ca.key" -CAcreateserial -days 2 \
    -extfile "$dir/san.ext" -out "$dir/tls.crt" >/dev/null 2>&1
}

# render_dex_config TEMPLATE ALICE_HASH BOB_HASH TTL: the template with every placeholder filled.
# A hash holds $ and /, so each value is escaped for sed. Fails when a placeholder is left.
render_dex_config() {
  local tmpl="$1" alice="$2" bob="$3" ttl="$4" out
  out="$(sed \
    -e "s|@ISSUER@|$(sed_escape "$DEX_ISSUER")|g" \
    -e "s|@ID_TOKEN_TTL@|$(sed_escape "$ttl")|g" \
    -e "s|@DOOR_CLIENT@|$(sed_escape "$DOOR_CLIENT")|g" \
    -e "s|@OTHER_CLIENT@|$(sed_escape "$OTHER_CLIENT")|g" \
    -e "s|@KMCTL_CLIENT@|$(sed_escape "$KMCTL_CLIENT")|g" \
    -e "s|@CREWFORGE_CLIENT@|$(sed_escape "$CREWFORGE_CLIENT")|g" \
    -e "s|@PILOT_CLIENT@|$(sed_escape "$PILOT_CLIENT")|g" \
    -e "s|@PILOT_REDIRECT_URI@|$(sed_escape "$PILOT_REDIRECT_URI")|g" \
    -e "s|@ALICE_HASH@|$(sed_escape "$alice")|g" \
    -e "s|@BOB_HASH@|$(sed_escape "$bob")|g" \
    "$tmpl")"
  if grep -q '@[A-Z_]*@' <<<"$out"; then
    echo "identity: the Dex configuration still has a placeholder" >&2
    return 1
  fi
  printf '%s\n' "$out"
}

sed_escape() { printf '%s' "$1" | sed -e 's/[\\|&]/\\&/g'; }

# b64url: base64url without padding, from stdin.
b64url() { openssl base64 -A | tr '+/' '-_' | tr -d '='; }

# forge_jwt KEYFILE ISS AUD SUB EXP: an RS256 token signed with KEYFILE, a key no issuer has.
# It stands for a token another issuer made, or one made up with the right issuer name: either
# way the door must refuse it.
forge_jwt() {
  local key="$1" iss="$2" aud="$3" sub="$4" exp="$5" header payload sig
  header="$(printf '{"alg":"RS256","typ":"JWT","kid":"forged"}' | b64url)"
  payload="$(jq -cn --arg iss "$iss" --arg aud "$aud" --arg sub "$sub" --argjson exp "$exp" \
    '{iss: $iss, aud: $aud, sub: $sub, exp: $exp, iat: (now | floor)}' | b64url)"
  sig="$(printf '%s.%s' "$header" "$payload" | openssl dgst -sha256 -sign "$key" | b64url)"
  printf '%s.%s.%s' "$header" "$payload" "$sig"
}

# jwt_claims TOKEN: the payload of a token, as JSON. For messages and tests; nothing is verified.
jwt_claims() {
  local p
  p="$(cut -d. -f2 <<<"$1" | tr '_-' '/+')"
  while [ $(( ${#p} % 4 )) -ne 0 ]; do p="${p}="; done
  printf '%s' "$p" | base64 -d 2>/dev/null
}

# kmctl_scope: the scopes kmctl, CrewForge and the Homelab Pilot web server ask for when the door's audience is not kmctl's own client id
# (kmctl's flow in internal/oidcauth): the cross-client scope makes the ID token name the door.
kmctl_scope() { printf 'openid profile email groups offline_access audience:server:client_id:%s' "$DOOR_CLIENT"; }

# password_grant PORT CA CLIENT SECRET USER PASSWORD [SCOPE]: Dex's ID token for a user, by the
# password grant, through a port-forward of the Dex Service on 127.0.0.1:PORT. Prints the ID token
# only. A public client (kmctl) has an empty SECRET.
password_grant() {
  local port="$1" ca="$2" client="$3" secret="$4" user="$5" password="$6" scope="${7:-openid email profile}" resp
  resp="$(curl -sS --fail-with-body --cacert "$ca" \
    --resolve "dex.${DEX_NAMESPACE}.svc:${port}:127.0.0.1" \
    -u "${client}:${secret}" \
    --data-urlencode grant_type=password \
    --data-urlencode "username=${user}" \
    --data-urlencode "password=${password}" \
    --data-urlencode "scope=${scope}" \
    "https://dex.${DEX_NAMESPACE}.svc:${port}/dex/token")" || { echo "identity: Dex refused the sign-in" >&2; return 1; }
  jq -er '.id_token' <<<"$resp"
}
