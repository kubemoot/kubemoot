#!/bin/sh
# usage: mcp.sh TOKEN(or -) METHOD [PARAMS_JSON]; runs inside a client pod, and prints the status line
# and the data of one MCP request made through the tool proxy of the namespace agw-test. A fourth
# argument is one more request header (the caller header a client must not be able to set).
T="$1"; M="$2"; P="${3:-{\}}"; X="${4:-}"
U=http://crew-tools.agw-test.svc:8080/mcp
A=""; [ "$T" != "-" ] && A="Authorization: Bearer $T"
init=$(curl -s -i -m 20 -X POST $U -H 'content-type: application/json' -H 'accept: application/json, text/event-stream' ${A:+-H "$A"} ${X:+-H "$X"} \
 -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"conformance","version":"1"}}}')
code=$(echo "$init" | head -1 | tr -d '\r')
sid=$(echo "$init" | tr -d '\r' | grep -i '^mcp-session-id:' | cut -d' ' -f2)
if [ -z "$sid" ]; then echo "$code"; echo "$init" | tail -2 | cut -c1-300; exit 0; fi
curl -s -m 20 -o /dev/null -X POST $U -H 'content-type: application/json' -H 'accept: application/json, text/event-stream' -H "mcp-session-id: $sid" ${A:+-H "$A"} ${X:+-H "$X"} -d '{"jsonrpc":"2.0","method":"notifications/initialized"}'
curl -s -m 20 -i -X POST $U -H 'content-type: application/json' -H 'accept: application/json, text/event-stream' -H "mcp-session-id: $sid" ${A:+-H "$A"} ${X:+-H "$X"} \
 -d "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"$M\",\"params\":$P}" | tr -d '\r' | grep -E '^HTTP|^data:|^\{' | cut -c1-1500
