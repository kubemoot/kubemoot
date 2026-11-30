#!/usr/bin/env bash
# The time scale of the test time gates: one resolver, one scaler. Sourced by lib.sh (so every
# test script has it) and by test/e2e/kmctl-dogfood.sh; tested by timescale.test.sh. Needs
# kubectl to read the scale and awk to scale; it needs nothing else, so it can be sourced alone.
#
# A test time gate is a wait that measures the crew or its models (a crew's answer, a model
# becoming available), not an infrastructure retry. Each one is written for a reference
# platform and multiplied by KubemootConfig spec.timeScale, so the same tests judge a cluster
# with more or less accelerator capacity fairly. The type, pattern and bounds are those of the
# fitness time scale (operator/pkg/fitnessscript/timescale.go); keep the two in step.
#
# spec.timeScale may be "auto": the operator derives the scale from the measured generation
# speeds and publishes it on KubemootConfig status.effectiveTimeScale. This resolver reads that
# one published value; it never derives the scale itself, so the shell, the fitness controllers
# and the realm record cannot disagree.

TIME_SCALE_MIN="0.001"
TIME_SCALE_MAX="1000"
# A scaled wait never goes below its reference x 0.1 or this many seconds, whichever is larger
# (and never above the reference itself, so a scale of 1 or less never lengthens a short wait).
TIME_SCALE_FLOOR_SECONDS=10
# The scale in force, set by resolve_time_scale; 1 until then. TIME_SCALE_RESOLVED is set once
# it has been read.
TIME_SCALE="1"
TIME_SCALE_RESOLVED=""

# Exit 0 when $1 is a plain positive decimal within the bounds.
time_scale_valid() {
    [[ "$1" =~ ^[0-9]+(\.[0-9]+)?$ ]] || return 1
    awk -v s="$1" -v lo="$TIME_SCALE_MIN" -v hi="$TIME_SCALE_MAX" 'BEGIN { exit !(s + 0 >= lo + 0 && s + 0 <= hi + 0) }'
}

# Seconds to wait before the one retry of an unreadable KubemootConfig.
TIME_SCALE_RETRY_DELAY="${TIME_SCALE_RETRY_DELAY:-2}"

# The scale is resolved once per run: the first resolve exports it as KUBEMOOT_TIME_SCALE_RESOLVED
# and every later resolve, in this script or in a script it starts, uses that value without
# reading KubemootConfig again, so one run never judges its gates on two scales even when the
# operator's derived "auto" value moves meanwhile. A run that must read afresh unsets the variable.

# Read the effective scale from KubemootConfig "default" (spec.timeScale, or the value the
# operator published when that is "auto") into TIME_SCALE.
# The read is tried twice. A missing or invalid value falls back to 1 and says so; so does a
# KubemootConfig that cannot be read, except when TIME_SCALE_REQUIRED=true (CI and the test
# Jobs set it): a run that cannot know its scale must not judge the crew on a guess, so it
# fails. Call it once at the start of a script, in the main shell (not in a $(...)), so the
# note is printed once.
resolve_time_scale() {
    if [ -n "${KUBEMOOT_TIME_SCALE_RESOLVED:-}" ]; then
        TIME_SCALE="$KUBEMOOT_TIME_SCALE_RESOLVED"
        TIME_SCALE_RESOLVED=1
        return 0
    fi
    resolve_time_scale_once || return $?
    export KUBEMOOT_TIME_SCALE_RESOLVED="$TIME_SCALE"
}

# One read of the scale from KubemootConfig; resolve_time_scale latches its result.
resolve_time_scale_once() {
    local raw
    TIME_SCALE="1"
    TIME_SCALE_RESOLVED=1
    if ! raw=$(kubectl get kubemootconfig default -o jsonpath='{.spec.timeScale}' 2>/dev/null); then
        sleep "$TIME_SCALE_RETRY_DELAY"
        raw=$(kubectl get kubemootconfig default -o jsonpath='{.spec.timeScale}' 2>/dev/null) || {
            if [ "${TIME_SCALE_REQUIRED:-}" = true ]; then
                echo "time scale: KubemootConfig 'default' not readable, and the time scale is required here" >&2
                return 1
            fi
            echo "time scale: KubemootConfig 'default' not readable, using 1"
            return 0
        }
    fi
    if [ "$raw" = auto ]; then
        resolve_published_time_scale
    elif [ -z "$raw" ]; then
        echo "time scale: spec.timeScale not set, using 1"
    elif time_scale_valid "$raw"; then
        TIME_SCALE="$raw"
    else
        echo "time scale: spec.timeScale '${raw}' is not a decimal between ${TIME_SCALE_MIN} and ${TIME_SCALE_MAX}, using 1"
    fi
}

# spec.timeScale is "auto": use the value the operator published on KubemootConfig status. A
# value that is not published yet (no measured generation speed, or an operator that does not
# derive it) is 1, and the operator's own note, when it left one, is printed.
resolve_published_time_scale() {
    local published note
    published=$(kubectl get kubemootconfig default -o jsonpath='{.status.effectiveTimeScale}' 2>/dev/null) || published=""
    note=$(kubectl get kubemootconfig default -o jsonpath='{.status.timeScaleNote}' 2>/dev/null) || note=""
    if time_scale_valid "$published"; then
        TIME_SCALE="$published"
        [ -z "$note" ] || echo "time scale: auto is ${published} (${note})"
    else
        echo "time scale: spec.timeScale is auto but the operator has not published a scale, using 1${note:+ (${note})}"
    fi
}

# Whole seconds from "300", "300s", "5m" or "1h". Prints nothing and fails for anything else,
# zero included.
duration_seconds() {
    local v="$1" n unit
    [[ "$v" =~ ^([0-9]+)([smh]?)$ ]] || return 1
    n="${BASH_REMATCH[1]}"
    unit="${BASH_REMATCH[2]}"
    n=$((10#$n))
    [ "$n" -gt 0 ] || return 1
    case "$unit" in
        m) n=$((n * 60)) ;;
        h) n=$((n * 3600)) ;;
        *) ;;
    esac
    echo "$n"
}

# The scaled seconds of a reference wait: ceil(reference x scale), raised to the floor.
# The reference is a positive whole number of seconds; anything else is an error.
# Args: reference_seconds [scale] (scale defaults to TIME_SCALE).
scaled_seconds() {
    if [[ ! "$1" =~ ^[0-9]+$ ]] || [ "$((10#$1))" -eq 0 ]; then
        echo "time scale: reference '$1' is not a positive number of seconds" >&2
        return 1
    fi
    awk -v ref="$1" -v s="${2:-$TIME_SCALE}" -v floor="$TIME_SCALE_FLOOR_SECONDS" 'BEGIN {
        x = sprintf("%.6f", ref * s) + 0
        n = int(x); if (n < x) n++
        f = int(ref / 10); if (f < ref / 10) f++
        if (f < floor) f = floor
        if (f > ref) f = int(ref)
        if (n < f) n = f
        print n
    }'
}

# Read the scale on first use, so a script that never called resolve_time_scale still scales.
ensure_time_scale() {
    [ -n "$TIME_SCALE_RESOLVED" ] || resolve_time_scale
}

# Scale a reference wait and say so. Sets the variable named by $2 and prints
# "time scale <s>: waiting up to <n>s (reference <m>s)". Args: reference_seconds varname
scale_wait() {
    local n
    ensure_time_scale || return 1
    n=$(scaled_seconds "$1") || return 1
    printf -v "$2" '%s' "$n"
    echo "time scale ${TIME_SCALE}: waiting up to ${n}s (reference ${1}s)"
}
