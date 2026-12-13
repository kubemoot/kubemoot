#!/usr/bin/env bash
# Download a Helm chart from a chart repository into a directory, trying up to three times.
# GitHub, which serves the NATS chart, now and then refuses a release download with a
# transient error; one failed download should not fail the whole quickstart.
# Usage: fetch-chart.sh REPO_NAME REPO_URL CHART DEST_DIR [VERSION]   prints the downloaded file's path.
# VERSION pins the chart; without it the newest is downloaded (a pinned install passes it).
# Environment: FETCH_ATTEMPTS (default 3), FETCH_RETRY_DELAY seconds before the first
# retry (default 10; each later retry waits that much longer).
set -euo pipefail

[ $# -eq 4 ] || [ $# -eq 5 ] || { echo "usage: fetch-chart.sh REPO_NAME REPO_URL CHART DEST_DIR [VERSION]" >&2; exit 64; }
repo_name="$1" repo_url="$2" chart="$3" dest="$4" version="${5:-}"
pull_args=()
[ -z "$version" ] || pull_args=(--version "$version")
attempts="${FETCH_ATTEMPTS:-3}" delay="${FETCH_RETRY_DELAY:-10}"
mkdir -p "$dest"

for attempt in $(seq 1 "$attempts"); do
  if helm repo add "$repo_name" "$repo_url" --force-update >/dev/null 2>&1 \
     && helm repo update "$repo_name" >/dev/null \
     && helm pull "$repo_name/$chart" --destination "$dest" "${pull_args[@]}" >/dev/null; then
    found="$(find "$dest" -maxdepth 1 -name "${chart}-*.tgz" | head -n 1)"
    [ -n "$found" ] && { echo "$found"; exit 0; }
  fi
  if [ "$attempt" -lt "$attempts" ]; then
    wait_s=$((delay * attempt))
    echo "fetch-chart: downloading $repo_name/$chart failed (attempt $attempt of $attempts); trying again in ${wait_s}s" >&2
    sleep "$wait_s"
  fi
done
echo "fetch-chart: could not download $repo_name/$chart from $repo_url after $attempts attempts" >&2
exit 1
