#!/usr/bin/env bash
# Helpers for the smoke test's "ask a crew a question" check. Sourced by test-smoke.sh;
# the pure functions are tested by ask.test.sh. Needs jq, and curl to ask through a door over HTTPS.

# The reference time gate of one question, in seconds, before the time scale multiplies it
# (lib-timescale.sh). The smoke test and the Integration Test workflow both read it.
# shellcheck disable=SC2034  # read by test-smoke.sh and the Integration Test workflow
SMOKE_ASK_REFERENCE=480

# First Ready crew that holds discussions, as "<namespace> <crew>". Reads `kubectl get crews -A
# -o json` on stdin; the file named by $1 holds `kubectl get agents -A -o json`. A crew holds
# discussions when an Agent it owns has discussRole coordinator (the operator sets
# KUBEMOOT_DISCUSS_COORDINATOR from it) and lists the general channel in discussChannels
# (KUBEMOOT_DISCUSS_CHANNELS); without both the runtime never orchestrates a thread.
# Prints nothing when no Ready crew qualifies.
first_discussion_crew() {
    jq -r --slurpfile agents "$1" '
        [$agents[0].items[]? | select(.spec.discussRole == "coordinator"
            and ((.spec.discussChannels // []) | index("general")))
         | .metadata.namespace as $ns | (.metadata.ownerReferences // [])[]
         | select(.kind == "Crew") | "\($ns)/\(.name)"] as $ok
        | [.items[]? | select(.status.phase == "Ready")
            | select("\(.metadata.namespace)/\(.metadata.name)" as $k | $ok | index($k))][0]
        // empty | "\(.metadata.namespace) \(.metadata.name)"'
}

# The crew to ask, as "<namespace> <crew>". SMOKE_CREW=<namespace>/<crew> wins when set;
# otherwise the first Ready discussion crew. Args: crews_json_file agents_json_file
pick_crew() {
    if [ -n "${SMOKE_CREW:-}" ]; then
        echo "${SMOKE_CREW%%/*} ${SMOKE_CREW#*/}"
    else
        first_discussion_crew "$2" <"$1"
    fi
}

# The question, asked as a real outside asker asks it: through the crew's door (the Moot's one
# gateway), the published path. The bus behind the door is crew-internal, one NATS account per
# namespace, so no asker publishes on it. The quickstart check (test/quickstart/ask-crew.sh) reaches
# the door through the API server's service proxy and the smoke test over HTTPS with its own
# ServiceAccount token; both build the request, read the stream and judge the answer here.

# The request body of a question. Args: question
door_body() {
    jq -cn --arg q "$1" '{message: $q}'
}

# The conversation id in the door's answer to a question (stdin).
door_conversation_id() {
    jq -r '.conversationId // empty'
}

# synthesis STREAM_FILE: print the synthesis of a discussion stream (server-sent events, one JSON
# object per "data:" line; the last synthesis wins); the phase events go to stderr. Fails on an
# error event.
synthesis() {
    jq -R -r 'select(startswith("data:")) | .[5:] | fromjson | select(.type == "phase")
        | "  \(.agent // "") \(.status // "") \(.signal // "")"' "$1" >&2 || return 1
    jq -R -s -r '[split("\n")[] | select(startswith("data:")) | .[5:] | fromjson] as $e
        | ($e | map(select(.type == "error")) | first) as $err
        | if $err then error("discussion error: " + ($err.error // "")) else
            ([$e[] | select(.type == "synthesis") | .content // ""] | last // "") end' "$1"
}

# check_answer ANSWER EXPECT: succeed when the answer exists, is not the gateway's refusal and
# mentions EXPECT, case-insensitive (an empty EXPECT asks for nothing more).
check_answer() {
    local answer="$1" expect="$2"
    [ -n "$answer" ] || { echo "no synthesis received" >&2; return 1; }
    case "$answer" in
        "The discussion could not be started"*) echo "the gateway could not start the discussion" >&2; return 1 ;;
    esac
    if [ -n "$expect" ] && ! grep -qi -- "$expect" <<<"$answer"; then
        echo "the answer does not mention '$expect'" >&2; return 1
    fi
}

# Ask a crew through its door over HTTPS with a Kubernetes bearer token (the door checks it with
# a TokenReview and a SubjectAccessReview for get on the Crew) and wait for the synthesis. The
# stream closes when the discussion is done, so the wait ends on that state; the timeout is the
# curl safety net. Prints the answer, or the reason on stderr. Args: namespace crew ca_file
# token_file timeout_seconds
door_ask_https() {
    local ns="$1" crew="$2" ca="$3" token_file="$4" timeout="$5" base reply conv stream header rc=0
    base="https://moot-door.${ns}.svc/api/v1/discussions/${crew}"
    reply=$(mktemp)
    stream=$(mktemp)
    header=$(mktemp)
    # The token goes in a header file, so it is not on the process list.
    printf 'Authorization: Bearer %s\n' "$(cat "$token_file")" >"$header"
    local -a auth=(--cacert "$ca" --max-time "$timeout" -H "@$header")
    if ! curl -fsS "${auth[@]}" -H 'Content-Type: application/json' \
        -d "$(door_body "Smoke check $(date +%s)-$RANDOM: reply with one short sentence.")" "$base" >"$reply"; then
        echo "the door refused or did not take the question" >&2; rc=1
    else
        conv=$(door_conversation_id <"$reply")
        if [ -z "$conv" ]; then echo "the door gave no conversation id" >&2; rc=1
        elif ! curl -fsS "${auth[@]}" "$base/$conv/stream" >"$stream"; then
            echo "the discussion stream of conversation $conv ended without a close (door unreachable or the safety timeout)" >&2; rc=1
        else
            synthesis "$stream" || rc=1
        fi
    fi
    rm -f "$reply" "$stream" "$header"
    return "$rc"
}
