#!/usr/bin/env bash
# Proves a quickstart answer was placed by the scheduler, from the discussion stream the
# quickstart already reads (server-sent events, one JSON object per "data:" line).
#
# Usage: check-placement.sh STREAM_FILE
#
# Every model call the scheduler placed is on the stream: the closing "done" event carries the
# receipt, whose calls list is every placed call of the round (the coordinator's and the
# agents'), and each agent's finding carries signalMeta.placementCalls. The script prints the
# server each call ran on and why, and fails (exit 1) when
#   - no call reports a placement (the stream names no scheduler decision at all),
#   - a call names no server (metadata.server is empty), or
#   - a call's pick reason says "static" (the call ran on a server nobody chose).
# Exit 2 is a usage error or an unreadable stream. Needs python3, like quickstart.sh.
set -euo pipefail

[ $# -eq 1 ] && [ -r "$1" ] || { echo "usage: check-placement.sh STREAM_FILE" >&2; exit 2; }

python3 -I -c '
import json, sys

def calls_of(event):
    kind = event.get("type")
    receipt = event.get("receipt")
    if kind == "done" and isinstance(receipt, dict):
        yield from (c for c in receipt.get("calls") or [] if isinstance(c, dict))
    meta = event.get("signalMeta")
    if isinstance(meta, dict):
        for c in meta.get("placementCalls") or []:
            if isinstance(c, dict):
                yield {**c, "agent": c.get("agent") or event.get("agent", "")}

calls = []
for line in open(sys.argv[1], encoding="utf-8"):
    if not line.startswith("data:"):
        continue
    try:
        event = json.loads(line[5:])
    except ValueError:
        sys.exit("quickstart: the discussion stream has a line that is not JSON: " + line[:80].strip())
    if isinstance(event, dict):
        calls.extend(calls_of(event))

if not calls:
    sys.exit("quickstart: no model call reports a placement, so nothing shows the scheduler placed the answer")

bad = []
for c in calls:
    server = str(c.get("server") or "")
    reason = str(c.get("reason") or "")
    who = c.get("agent") or "coordinator"
    print("  placed %s %s on %s (%s): %s" % (who, c.get("model") or "?", server or "?", c.get("policy") or "?", reason or "no reason"))
    if not server:
        bad.append("%s: the call names no server" % who)
    if "static" in reason.lower():
        bad.append("%s: the pick reason says static: %s" % (who, reason))
if bad:
    sys.exit("quickstart: placement check failed:\n  " + "\n  ".join(bad))
print("placement: %d call(s), each placed on a server the scheduler chose" % len(calls))
' "$1"
