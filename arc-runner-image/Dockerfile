# Custom ARC runner image for the homelab-runners scale set.
#
# The stock ghcr.io/actions/actions-runner image is missing system packages our
# CI workflows assume:
#   - libatomic1: the Node 26 binary (actions/setup-node@v6) links against
#     libatomic.so.1; without it setup-node crashes on its first `node` call.
#   - make, jq: used by various workflows that previously hand-rolled around the gaps.
#   - xz-utils: build-sandbox-tools.sh unpacks the pinned static curl (an .xz archive).
#   - gnupg, dirmngr: SonarSource/sonarqube-scan-action verifies the scanner's GPG
#     signature, and gpg needs dirmngr to fetch the signing key.
#   - gettext-base (envsubst): sigstore/cosign-installer expands its install path with it.
#   - shellcheck: the architecture fitness job lints its scripts, as the hosted runners can.
#   - the shared libraries headless Chrome links against (libnss3 and the X, GTK-free
#     rendering, font and sound libraries): kubemoot-docs' Staging accessibility and
#     Lighthouse checks run Chrome for Testing, which the hosted runners can start. The
#     last RUN fails the build when one is missing.
#   - gh (GitHub CLI) and yq (mikefarah): release scripts and their tests call both, and
#     the hosted runners carry them. Each is a pinned release, checked against its
#     published SHA-256; Dependabot does not see these, so bump them by hand with the
#     checksum from the release's own checksum file.
#
# The FROM line is the one source of the runner version: the build workflow tags the
# image <runner version>-homelab from it, and Dependabot bumps it.
#
# Built + pushed by .github/workflows/build-arc-runner-image.yaml (in-cluster Buildah,
# the push path to Harbor that stays off Cloudflare). Referenced from the homelab
# OpenTofu arc-runner-scale-set module via its `runner_image` variable.
FROM ghcr.io/actions/actions-runner:2.338.2@sha256:6d0b2d80d80f143f77dcb676e50920100bbb547e39e883454d57f45ab8c31300

USER root
RUN apt-get update \
    && apt-get install -y --no-install-recommends libatomic1 make jq xz-utils gnupg dirmngr gettext-base shellcheck \
       libnss3 libnspr4 libatk1.0-0t64 libatk-bridge2.0-0t64 libcups2t64 libdrm2 libxkbcommon0 \
       libxcomposite1 libxdamage1 libxfixes3 libxrandr2 libgbm1 libpango-1.0-0 libcairo2 \
       libasound2t64 libxshmfence1 fonts-liberation \
    && rm -rf /var/lib/apt/lists/*

# Renovate updates the gh and yq pins below (a dashboard-approved pull request); it cannot
# compute a checksum, so update each SHA256 beside its version in the same pull request.
# renovate: datasource=github-releases depName=cli/cli extractVersion=^v(?<version>.+)$
ARG GH_VERSION=2.106.0
ARG GH_SHA256=a476449fa9625413c54a3734eded62e9e480e49f421ff08e7f3b3879c059a033
# renovate: datasource=github-releases depName=mikefarah/yq extractVersion=^v(?<version>.+)$
ARG YQ_VERSION=4.54.3
ARG YQ_SHA256=129534601871538efe0ba4c5e62a34fb1d5f469bcb975c4fddeb467d82974973
RUN set -eu \
    && cd /tmp \
    && curl -fsSLo gh.tar.gz "https://github.com/cli/cli/releases/download/v${GH_VERSION}/gh_${GH_VERSION}_linux_amd64.tar.gz" \
    && echo "${GH_SHA256}  gh.tar.gz" | sha256sum -c - \
    && tar -xzf gh.tar.gz \
    && install -m 0755 "gh_${GH_VERSION}_linux_amd64/bin/gh" /usr/local/bin/gh \
    && curl -fsSLo yq "https://github.com/mikefarah/yq/releases/download/v${YQ_VERSION}/yq_linux_amd64" \
    && echo "${YQ_SHA256}  yq" | sha256sum -c - \
    && install -m 0755 yq /usr/local/bin/yq \
    && rm -rf /tmp/gh.tar.gz "/tmp/gh_${GH_VERSION}_linux_amd64" /tmp/yq \
    && gh --version \
    && yq --version \
    && shellcheck --version
USER runner

# Headless Chrome starts only when every library it links against is present.
RUN for lib in libnss3.so libnspr4.so libatk-1.0.so.0 libatk-bridge-2.0.so.0 libcups.so.2 libdrm.so.2 \
      libxkbcommon.so.0 libXcomposite.so.1 libXdamage.so.1 libXfixes.so.3 libXrandr.so.2 libgbm.so.1 \
      libpango-1.0.so.0 libcairo.so.2 libasound.so.2; do \
      /usr/sbin/ldconfig -p | grep -q "${lib}" || { echo "missing ${lib}" >&2; exit 1; }; \
    done
