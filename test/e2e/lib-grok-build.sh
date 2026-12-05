#!/usr/bin/env bash
# Helpers of the Grok Build end to end test (grok-build.sh). Sourced, never run. The functions here need
# no cluster and no Grok Build, so a short test (.github/scripts/test-grok-build-e2e.sh) proves them
# against recorded streams. Needs jq, sha256sum and awk.

# The release this test is written against and the checksum of its linux x86_64 binary. Grok Build
# publishes no checksum file and no GitHub release, so the pin is the checksum of the artifact at
# https://x.ai/cli/grok-<version>-linux-x86_64 (also at storage.googleapis.com/grok-build-public-artifacts/cli),
# computed once from the pinned version's download. A new version is a deliberate edit of both lines.
# shellcheck disable=SC2034  # read by grok-build.sh and its test
GROK_PINNED_VERSION="1.0.104"
# shellcheck disable=SC2034
GROK_PINNED_SHA256="04d1d6192c3e9f0f3ae1b646444309d79e6fa9ec02bbcc7ba57f384b8d0406b1"

# grok_checksum_ok FILE SHA256: 0 when the file's sha256 is SHA256.
grok_checksum_ok() {
    local file="$1" want="$2" got
    [ -f "$file" ] || return 1
    got="$(sha256sum "$file" | awk '{print $1}')"
    [ "$got" = "$want" ]
}

# grok_fetch VERSION SHA256 DEST: downloads the pinned binary to DEST and verifies it. An existing
# DEST that already matches is kept. A file that does not match is deleted and the call fails: an
# unverified binary is never left where it could be run.
grok_fetch() {
    local version="$1" want="$2" dest="$3" base url
    if grok_checksum_ok "$dest" "$want"; then return 0; fi
    rm -f "$dest"
    for base in https://x.ai/cli https://storage.googleapis.com/grok-build-public-artifacts/cli; do
        url="${base}/grok-${version}-linux-x86_64"
        if curl -fsSL --retry 3 --max-time 600 -o "$dest" "$url" && grok_checksum_ok "$dest" "$want"; then
            chmod +x "$dest"
            return 0
        fi
        rm -f "$dest"
    done
    echo "grok-build: could not fetch grok ${version} with sha256 ${want}" >&2
    return 1
}

# grok_write_config HOME_DIR MODEL_BASE_URL MODEL_NAME: writes the config.toml of an isolated GROK_HOME.
# The model is an OpenAI-compatible server inside the cluster. Grok Build refuses to start a custom
# model with no key, so the model gets a placeholder api_key; the server inside the cluster ignores it,
# and no xAI key and no login token exist in this home. Everything that talks to xAI is switched
# off: product telemetry, session trace upload, feedback, the online model catalog and the update check.
grok_write_config() {
    local home="$1" base="$2" model="$3"
    mkdir -p "$home"
    cat >"$home/config.toml" <<EOF
[models]
default = "cluster"

[model.cluster]
model = "${model}"
base_url = "${base}"
name = "Cluster model"
api_key = "unused"
context_window = 32768

[features]
telemetry = false
feedback = false
remote_fetch = false

[cli]
auto_update = false

[telemetry]
mixpanel_enabled = false
trace_upload = false
EOF
}

# grok_mcp_calls STREAM: one line per finished liaison tool call in a streaming-json stream, as
# "<tool> <ok|error> <status>", where status is the "status" of the tool's JSON result ("-" when the
# result has none). The liaison's settled marker is status "answered" together with a non-empty
# "answer" field; "answered" with no answer is reported as "answered-empty", so only a settled crew
# answer reads "answered". Wording is never read: a progress message is status "pending" whatever its
# text says. Only calls to the MCP server named kubemoot count.
grok_mcp_calls() {
    jq -r '
        select(.type == "tool_call_update" and (.rawOutput.type? == "MCP") and (.rawOutput.server_name? == "kubemoot"))
        | .rawOutput as $r
        | if ($r.output | has("OkayOutput"))
          then "\($r.tool_name) ok \((try ($r.output.OkayOutput | fromjson
              | if .status == "answered" then (if ((.answer // "") | length) > 0 then "answered" else "answered-empty" end) else .status end) catch null) // "-")"
          else "\($r.tool_name) error -" end' "$1"
}

# grok_answer_text STREAM: the agent's final text, the "text" events joined.
grok_answer_text() {
    jq -rj 'select(.type == "text") | .data // empty' "$1"
}

# grok_stream_check STREAM CREW: prints one line per problem and returns 1 when the stream is not a
# crew answered through the liaison. The checks are about what happened, never about the answer's
# wording:
#   - a liaison tool call finished (Grok Build reached the liaison);
#   - list_crews or ask was called, then get_answer, and the last get_answer reported "answered"
#     (or ask itself returned the settled answer inside its own wait, status "answered" with the answer, in
#     which case there is no ticket to poll; an ask that returned progress is not that);
#   - no tool call ended in an error, and the stream has no error event and ends with "end";
#   - the final text is not empty and names the crew.
grok_stream_check() {
    local stream="$1" crew="$2" calls answer problems=0
    note() { echo "grok-build: $*"; problems=$((problems + 1)); }
    [ -s "$stream" ] || { note "the stream is empty: Grok Build produced no output"; return 1; }
    calls="$(grok_mcp_calls "$stream")"
    if [ -z "$calls" ]; then
        note "no liaison tool call finished: Grok Build did not reach the liaison, or never called its tools"
    else
        grep -q ' error ' <<<"$calls" && note "a liaison tool call ended in an error: $(grep ' error ' <<<"$calls" | head -n 1)"
        if ! grep -qE '^(list_crews|ask) ' <<<"$calls"; then
            note "neither list_crews nor ask was called"
        fi
        if ! grep -q '^get_answer ' <<<"$calls"; then
            grep -q '^ask ok answered$' <<<"$calls" || note "get_answer was never called, and ask did not return a settled answer (status answered with an answer)"
        else
            [ "$(grep '^get_answer ' <<<"$calls" | tail -n 1)" = "get_answer ok answered" ] ||
                note "the last get_answer did not report answered: $(grep '^get_answer ' <<<"$calls" | tail -n 1)"
        fi
    fi
    jq -e 'select(.type == "error")' "$stream" >/dev/null 2>&1 && note "the stream holds an error event: $(jq -c 'select(.type == "error") | .message' "$stream" | head -n 1)"
    [ "$(jq -r 'select(.type == "end") | .stopReason' "$stream" | tail -n 1)" = end_turn ] || note "the stream does not end with an end event whose stopReason is end_turn"
    answer="$(grok_answer_text "$stream")"
    if [ -z "${answer//[[:space:]]/}" ]; then
        note "the final answer is empty"
    elif ! grep -qiF -- "$crew" <<<"$answer"; then
        note "the final answer does not name the crew '${crew}'"
    fi
    [ "$problems" -eq 0 ]
}
