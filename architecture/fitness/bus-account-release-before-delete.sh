#!/usr/bin/env bash
# Rule: bus-account-release-before-delete
# ADL: ASSERT [bus-account-release-before-delete] the operator releases an account's JetStream storage cap (ReleaseStorage: its certificate pushed once with the limits at zero, acknowledged by the server) before it deletes the account, so the next account is not refused as not fitting the file store until the server restarts
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: a small script (awk over the sources).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init bus-account-release-before-delete "${1:-}"
manager=operator/internal/busacct/manager.go
resolver=operator/pkg/natsaccounts/resolver.go
if [ ! -f "${manager}" ] || [ ! -f "${resolver}" ]; then
  arch_fail "${manager} or ${resolver} is missing: nothing says how an account is deleted"
else
  rel="$(awk '/^func \(a \*Authority\) ReleaseStorage\(/ {p=1} p {print} p && /^}/ {exit}' "${resolver}")"
  if [ -z "${rel}" ]; then arch_fail "${resolver} has no ReleaseStorage: the push that frees an account's storage cap"; else
    grep -qF 'AccountSpec{Name: name}' <<<"${rel}" || arch_fail "ReleaseStorage does not sign the account with no storage (a spec with no DiskBytes)"
    grep -qF 'Push(' <<<"${rel}" || arch_fail "ReleaseStorage does not push the certificate and wait for the server's answer"
  fi
  del="$(awk '/^func \(m \*Manager\) DeleteNamespace\(/ {p=1} p {print} p && /^}/ {exit}' "${manager}")"
  if [ -z "${del}" ]; then arch_fail "${manager} has no DeleteNamespace"; else
    release="$(grep -nF '.ReleaseStorage(' <<<"${del}" | head -n 1 | cut -d: -f1)"
    gone="$(grep -nE '\.Delete\(nc,' <<<"${del}" | head -n 1 | cut -d: -f1)"
    [ -n "${gone}" ] || arch_fail "DeleteNamespace never deletes the account: the rule has nothing to guard"
    { [ -n "${release}" ] && { [ -z "${gone}" ] || [ "${release}" -lt "${gone}" ]; }; } ||
      arch_fail "DeleteNamespace deletes the account without first releasing its storage cap (ReleaseStorage): the server keeps the cap counted until it restarts"
  fi
fi
arch_done
