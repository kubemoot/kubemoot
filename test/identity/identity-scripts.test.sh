#!/usr/bin/env bash
# shellcheck disable=SC2016
# Tests for the logic in lib.sh and the argument handling of token.sh: the Dex configuration is
# rendered whole, a password hash reads as Dex wants, a forged token has the shape the door must
# refuse, and a missing tool or a wrong argument stops with a clear message. Nothing touches a
# cluster.
# Usage: bash test/identity/identity-scripts.test.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib.sh
source "$here/lib.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0

check() { # NAME EXPECTED_SUBSTRING OUTPUT
  if grep -qF -- "$2" <<<"$3"; then echo "ok   $1"; else
    echo "FAIL $1: want [$2] in:"; echo "$3"; failures=$((failures + 1)); fi
}
refute() { # NAME UNWANTED_SUBSTRING OUTPUT
  if grep -qF -- "$2" <<<"$3"; then
    echo "FAIL $1: did not want [$2] in:"; echo "$3"; failures=$((failures + 1)); else echo "ok   $1"; fi
}

# --- render_dex_config -------------------------------------------------------------------
# A bcrypt hash holds $ and /, and the substitution must keep both.
alice='$2a$10$abc/def.ghiJKLmnoPQRstuvwxyz0123456789ABCDEFGHIJKLMNOP'
bob='$2a$10$ZYX/wvu.tsrQPOnmlKJIhgfedcba9876543210ZYXWVUTSRQPONML'
out="$(render_dex_config "$here/dex-config.yaml.tmpl" "$alice" "$bob" 15s)"
check "the configuration names the issuer" "issuer: https://dex.dex.svc:5556/dex" "$out"
check "the token lifetime is filled in" "idTokens: 15s" "$out"
check "alice's hash is kept whole" "hash: \"$alice\"" "$out"
check "bob's hash is kept whole" "hash: \"$bob\"" "$out"
check "the door's client is declared" "id: kubemoot-door" "$out"
check "another client is declared, for the wrong-audience case" "id: other-application" "$out"
check "kmctl's public client is declared" "id: kmctl" "$out"
check "kmctl's client is public, with no secret" "public: true" "$out"
check "CrewForge's client is declared" "id: crewforge" "$out"
check "the door's client trusts CrewForge's too" "- crewforge" "$(awk '/trustedPeers:/ { getline; getline; print }' <<<"$out")"
refute "kmctl's public client lists no redirectURIs, so Dex allows any loopback port" "redirectURIs" "$(awk '/id: kmctl/ { getline; getline; print }' <<<"$out")"
refute "CrewForge's public client lists no redirectURIs" "redirectURIs" "$(awk '/id: crewforge/ { getline; getline; print }' <<<"$out")"
check "the door's client trusts kmctl's, so cross-client tokens are issued" "- kmctl" "$(awk '/trustedPeers:/ { getline; print }' <<<"$out")"
refute "kmctl's client has no secret" "secretEnv: KMCTL" "$out"
check "the Homelab Pilot web server's client is declared" "id: homelab-pilot" "$out"
check "the web server's client holds a secret from the environment" "secretEnv: PILOT_CLIENT_SECRET" "$out"
check "the web server's client lists its one redirect URI exactly" "- http://localhost:3000/pilot/auth/callback" "$(awk '/id: homelab-pilot/ { f=1 } f && /redirectURIs:/ { getline; print; exit }' <<<"$out")"
check "the door's client trusts the web server's, so cross-client tokens are issued" "- homelab-pilot" "$(awk '/trustedPeers:/ { getline; getline; getline; print }' <<<"$out")"
refute "the web server's client is not public" "public: true" "$(awk '/id: homelab-pilot/ { f=1 } f && /id: other-application/ { exit } f' <<<"$out")"
refute "no placeholder is left" "@ALICE_HASH@" "$out"
check "the password grant is on" "passwordConnector: local" "$out"

printf 'issuer: @LEFT_OVER@\n' >"$work/bad.tmpl"
if render_dex_config "$work/bad.tmpl" a b 1h >/dev/null 2>"$work/err"; then
  echo "FAIL a template with an unknown placeholder rendered"; failures=$((failures + 1))
else check "a placeholder that is not filled in stops the render" "placeholder" "$(cat "$work/err")"; fi

# shellcheck disable=SC2034 # read by render_dex_config
DEX_ISSUER='https://dex.other.svc:5556/dex' out="$(render_dex_config "$here/dex-config.yaml.tmpl" a b 1h)"
check "the issuer can be set" "issuer: https://dex.other.svc:5556/dex" "$out"

# --- bcrypt_hash -------------------------------------------------------------------------
mkdir -p "$work/bin"
cat >"$work/bin/htpasswd" <<'STUB'
#!/bin/sh
printf ':$2y$10$stubstubstubstubstubstuOstubstubstubstubstubstubstubstu\n'
STUB
chmod +x "$work/bin/htpasswd"
hash="$(PATH="$work/bin:$PATH" bcrypt_hash secret)"
check "the hash has the prefix Dex documents" '$2a$10$' "$hash"
refute "the htpasswd prefix is replaced" '$2y$' "$hash"
refute "the colon and the newline htpasswd prints are dropped" ':' "$hash"

# --- random_secret -----------------------------------------------------------------------
a="$(random_secret)"; b="$(random_secret)"
if [ "$a" != "$b" ]; then echo "ok   two secrets differ"; else echo "FAIL two secrets are equal"; failures=$((failures + 1)); fi
if [[ "$a" =~ ^[A-Za-z0-9_-]{32}$ ]]; then echo "ok   a secret is 32 URL-safe characters"; else
  echo "FAIL a secret is not 32 URL-safe characters: $a"; failures=$((failures + 1)); fi

# --- forge_jwt ---------------------------------------------------------------------------
openssl genrsa -out "$work/forger.pem" 2048 >/dev/null 2>&1
token="$(forge_jwt "$work/forger.pem" https://evil.example/dex kubemoot-door mallory 4102444800)"
claims="$(jwt_claims "$token")"
check "a forged token names the issuer it claims" '"iss":"https://evil.example/dex"' "$claims"
check "a forged token names the audience" '"aud":"kubemoot-door"' "$claims"
if [ "$(awk -F. '{print NF}' <<<"$token")" -eq 3 ]; then echo "ok   a forged token has three parts"; else echo "FAIL a forged token does not have three parts"; failures=$((failures + 1)); fi
check "a forged token says RS256" 'RS256' "$(cut -d. -f1 <<<"$token" | tr '_-' '/+' | base64 -d 2>/dev/null || true)"
openssl rsa -in "$work/forger.pem" -pubout -out "$work/forger.pub" >/dev/null 2>&1
sig_file="$work/sig"
cut -d. -f3 <<<"$token" | tr '_-' '/+' | { cat; echo '=='; } | base64 -d 2>/dev/null >"$sig_file" || true
if printf '%s' "$(cut -d. -f1,2 <<<"$token")" | openssl dgst -sha256 -verify "$work/forger.pub" -signature "$sig_file" >/dev/null 2>&1; then
  echo "ok   the forged token verifies with the forger's own key only"; else
  echo "FAIL the forged token's signature does not verify with its own key"; failures=$((failures + 1)); fi

openssl genrsa -out "$work/other.pem" 2048 >/dev/null 2>&1
openssl rsa -in "$work/other.pem" -pubout -out "$work/other.pub" >/dev/null 2>&1
if printf '%s' "$(cut -d. -f1,2 <<<"$token")" | openssl dgst -sha256 -verify "$work/other.pub" -signature "$sig_file" >/dev/null 2>&1; then
  echo "FAIL the forged token verifies with another key"; failures=$((failures + 1)); else
  echo "ok   the forged token does not verify with another key"; fi

# --- kmctl_scope ---------------------------------------------------------------------------
scope="$(kmctl_scope)"
check "kmctl asks for the door's audience through the cross-client scope" "audience:server:client_id:kubemoot-door" "$scope"
check "kmctl asks for a refresh token" "offline_access" "$scope"
scope="$(DOOR_CLIENT=other-door kmctl_scope)"
check "the cross-client scope follows the door's client" "audience:server:client_id:other-door" "$scope"

# --- identity_need and token.sh ----------------------------------------------------------
check "a missing tool is named" "missing tool: no-such-tool-here" "$(identity_need no-such-tool-here 2>&1 || true)"
out="$(bash "$here/token.sh" mallory 2>&1 || true)"; check "token.sh refuses an unknown user" "usage: token.sh" "$out"
out="$(IDENTITY_STATE_DIR=$work bash "$here/token.sh" alice nobody 2>&1 || true)"; check "token.sh refuses an unknown audience" "usage: token.sh" "$out"
check "token.sh's usage names the kmctl audiences" "kmctl-plain" "$(IDENTITY_STATE_DIR=$work bash "$here/token.sh" alice nobody 2>&1 || true)"
check "token.sh's usage names the web server audiences" "pilot-plain" "$(IDENTITY_STATE_DIR=$work bash "$here/token.sh" alice nobody 2>&1 || true)"
out="$(env -u IDENTITY_STATE_DIR bash "$here/token.sh" alice 2>&1 || true)"; check "token.sh needs the state directory" "IDENTITY_STATE_DIR" "$out"

[ "$failures" -eq 0 ] || { echo "$failures failed"; exit 1; }
echo "all passed"
