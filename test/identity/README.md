# Identity test fixtures

The reference identity provider (Dex) for kind, and the two-person test that checks the door.

Kubemoot ships no identity provider. A namespace's Moot names any OpenID Connect provider in
`spec.door.access.oidc` (see `docs/concepts/who-is-asking.md`). Dex is the reference one: small,
Apache-2.0, and it federates to the directory an install already has. These files live in `test/`
rather than `quickstart/` because they are a CI fixture first: the installer manifests in `quickstart/` are attached to the release,
and the staging workflow runs these from the commit it stages.

| File | What it is |
|------|------------|
| `dex.yaml` | The Dex Deployment and Service, the image pinned by digest |
| `dex-config.yaml.tmpl` | Dex's configuration: HTTPS, a password database with alice and bob, and the clients of the door, kmctl, CrewForge, the Homelab Pilot web server and one other application |
| `install-dex.sh` | Makes a throwaway CA, the passwords and client secrets, installs Dex, prints the Moot settings |
| `token.sh` | Prints an ID token for alice or bob by the password grant |
| `two-person.sh` | The medium-tier end to end test (the `identity` job of the Staging workflow) |
| `identity-scripts.test.sh` | Short tests of the script logic (no cluster) |
| `lib.sh` | Functions the scripts share |

To update Dex, change the tag and the digest in `dex.yaml` together, from the
[release page](https://github.com/dexidp/dex/releases) and `crane digest ghcr.io/dexidp/dex:<tag>`.

The generated state (certificate authority and key, passwords, client secrets) is written with mode 0700 to `IDENTITY_STATE_DIR`, or to a temporary directory the two-person test removes on exit (`KEEP_CLUSTER=1` keeps it with the cluster). A directory you name is never removed.
