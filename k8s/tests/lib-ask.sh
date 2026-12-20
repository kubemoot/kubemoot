#!/usr/bin/env bash
# Helpers for the smoke test's "ask a crew a question" check. Sourced by test-smoke.sh;
# the pure functions are tested by ask.test.sh. Needs jq (and, to talk to the bus, nats).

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

# The bus is in operator mode: every connection needs a credential of the account it works in, and
# an anonymous or foreign one is refused. The smoke test asks the way a person troubleshooting a
# namespace gets in: a short-lived BusAccess for the one crew's namespace, which the operator mints
# as a user of that namespace's account (docs/operating/bus-accounts.md, Break-glass access). It
# opens no other account, and the test deletes it when it is done.
SMOKE_BUS_ACCESS="${SMOKE_BUS_ACCESS:-smoke-ask}"

# The BusAccess that lets the smoke test publish and read in one namespace's account. It publishes
# the crew's question, so it writes; the longest duration the operator allows covers both questions.
# Args: name namespace
bus_access_json() {
    jq -cn --arg n "$1" --arg ns "$2" \
        '{apiVersion: "kubemoot.ai/v1alpha1", kind: "BusAccess", metadata: {name: $n},
          spec: {namespace: $ns, duration: "60m", write: true,
                 reason: "the smoke test asks a crew a question on the bus and reads its answer"}}'
}

# Make the BusAccess, wait until the operator has issued it (phase Active, a state, not a delay;
# the timeout is only the safety net), and write its credential to a file. Args: name namespace file
grant_bus_access() {
    local name="$1" ns="$2" file="$3" secret secret_ns
    kubectl delete busaccess "$name" --ignore-not-found >/dev/null 2>&1 || true
    bus_access_json "$name" "$ns" | kubectl create -f - >/dev/null || return 1
    kubectl wait --for=jsonpath='{.status.phase}'=Active "busaccess/$name" \
        --timeout="${BUS_ACCESS_TIMEOUT:-120}s" >/dev/null || return 1
    secret=$(kubectl get busaccess "$name" -o jsonpath='{.status.secretName}') || return 1
    secret_ns=$(kubectl get busaccess "$name" -o jsonpath='{.status.secretNamespace}') || return 1
    kubectl get secret "$secret" -n "$secret_ns" -o jsonpath='{.data.nats\.creds}' | base64 -d >"$file" || return 1
    [ -s "$file" ]
}

# End the access: the operator revokes the user and removes the Secret. Args: name
revoke_bus_access() {
    kubectl delete busaccess "$1" --ignore-not-found >/dev/null 2>&1 || true
}

# The message the dashboard's Stop button sends. Args: threadId namespace crew
stop_json() {
    jq -cn --arg t "$1" --arg m "stop-$RANDOM$RANDOM" \
        '{messageId: $m, threadId: $t, agentName: "human", messageType: "stop_requested",
          content: "Smoke check ended without an answer", channel: "general",
          timestamp: (now | strftime("%Y-%m-%dT%H:%M:%SZ")), metadata: {reason: "manual_stop"}}'
}

# Close a thread nobody answered, so a failed run leaves no active thread behind.
# Args: url namespace crew threadId
stop_thread() {
    nats pub -s "$1" "kubemoot.discuss.${2}.${3}.general.${4}" "$(stop_json "$4" "$2" "$3")" >/dev/null 2>&1 || true
}

# The question a person asks in the dashboard: a thread_start on the crew's general channel.
# Args: threadId messageId namespace crew question
thread_start_json() {
    jq -cn --arg t "$1" --arg m "$2" --arg ns "$3" --arg c "$4" --arg q "$5" \
        '{messageId: $m, threadId: $t, agentName: "human", messageType: "thread_start",
          content: $q, channel: "general", metadata: {crew: $c, namespace: $ns}}'
}

# A queued request for the crew's coordinator (kubemoot.request.<ns>.<crew>).
# Args: conversationId namespace crew question
request_json() {
    jq -cn --arg id "$1" --arg ns "$2" --arg c "$3" --arg q "$4" \
        '{message: $q, conversationId: $id, namespace: $ns, crew: $c,
          timestamp: (now | strftime("%Y-%m-%dT%H:%M:%SZ")), use_rag: false, use_tools: false}'
}

# Exit 0 when the capture file (one JSON message per line) holds a synthesis on the thread.
# Args: file threadId
has_synthesis() {
    jq -R -e --arg t "$2" 'fromjson? | select(.threadId == $t and .messageType == "synthesis")' \
        "$1" >/dev/null 2>&1
}

# The thread the crew started for a queued request: the threadId of the first message whose
# content carries the marker. Prints nothing until one is seen. Args: file marker
thread_for_marker() {
    jq -R -r --arg k "$2" 'fromjson? | select((.content // "") | contains($k)) | .threadId' \
        "$1" 2>/dev/null | head -n 1
}

# One line naming the last message on the thread, for a failure report. Args: file threadId
last_message_on() {
    local line
    line=$(jq -R -r --arg t "$2" \
        'fromjson? | select(.threadId == $t) | "\(.messageType) from \(.agentName)"' "$1" 2>/dev/null | tail -n 1)
    echo "${line:-no message seen on the thread}"
}

# Wait for a state, not a duration: poll `check_cmd` until it succeeds, the capture process
# dies, or the safety timeout passes. Returns 0 on success, 1 on timeout, 2 when the
# capture process died. Args: check_cmd capture_pid timeout_seconds
wait_until() {
    local check="$1" pid="$2" timeout="$3" start
    start=$(date +%s)
    while ! eval "$check"; do
        kill -0 "$pid" 2>/dev/null || return 2
        [ $(($(date +%s) - start)) -lt "$timeout" ] || return 1
        sleep 3
    done
}

# Ask one crew a question by `how` (bus or queue) and wait for its synthesis.
# Args: how namespace crew nats_url timeout_seconds. Prints progress; returns 0 on an answer.
ask_crew() {
    local how="$1" ns="$2" crew="$3" url="$4" timeout="$5"
    local marker log thread payload rc=0
    # The marker is unique, so the test finds its thread by it; the question says it once.
    marker="$(date +%s)-$RANDOM"
    local question="Smoke check ${marker}: reply with one short sentence."
    log=$(mktemp)
    nats sub -s "$url" --raw "kubemoot.discuss.${ns}.${crew}.>" >"$log" 2>&1 &
    local sub=$!
    sleep 1
    if [ "$how" = bus ]; then
        thread="smoke${RANDOM}${RANDOM}"
        payload=$(thread_start_json "$thread" "msg-${marker}" "$ns" "$crew" "$question")
        nats pub -s "$url" "kubemoot.discuss.${ns}.${crew}.general.${thread}" "$payload" >/dev/null || rc=3
    else
        payload=$(request_json "smoke-${marker}" "$ns" "$crew" "$question")
        nats pub -s "$url" "kubemoot.request.${ns}.${crew}" "$payload" >/dev/null || rc=3
        if [ "$rc" = 0 ]; then
            wait_until "[ -n \"\$(thread_for_marker '$log' '$marker')\" ]" "$sub" "$timeout" || rc=$?
            thread=$(thread_for_marker "$log" "$marker")
            [ -n "$thread" ] || thread="(no thread started for $marker)"
        fi
    fi
    if [ "$rc" = 0 ]; then
        wait_until "has_synthesis '$log' '$thread'" "$sub" "$timeout" || rc=$?
    fi
    case "$rc" in 1|2) case "$thread" in "("*|"") ;; *) stop_thread "$url" "$ns" "$crew" "$thread" ;; esac ;; esac
    kill "$sub" 2>/dev/null || true
    case "$rc" in
        0) echo "answered on thread ${thread}" ;;
        3) echo "publish failed" ;;
        2) echo "bus subscription ended early; thread ${thread}" ;;
        *) echo "no synthesis within ${timeout}s on thread ${thread}; last message: $(last_message_on "$log" "$thread")" ;;
    esac
    rm -f "$log"
    return "$rc"
}
