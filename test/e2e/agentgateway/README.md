# Tool gateway line, end to end

`run.sh` runs agentgateway in front of the Kubemoot gateway on a throwaway kind cluster (tier: medium). It uses
its own kubeconfig, deletes the cluster when it ends (`KEEP_CLUSTER=1` keeps it for a look), and never touches the
caller's context.

What runs: the Gateway API CRDs, agentgateway v1.8.1 (images pinned by digest), the Kubemoot gateway (its
`bootJar`, mounted from the kind node into a digest-pinned JRE image), the "everything" MCP server, a stand-in for
the tool index, and two callers in two namespaces with projected tokens for the audience `kubemoot-mcp-gateway`.
The proxy's objects, the caller list and the NetworkPolicy come from the operator's own code
(`operator/internal/gateway/agentgateway`, `gateway.CallerListJSON`, `netpol.GatewayToolPort` with the proxy as its first peer) through
`TestWriteRenderedManifests`.

Needs kind (with a CNI that enforces NetworkPolicy, as kindnet does), kubectl, helm, jq, go, openssl and a JDK 25.

## Checks

| Area | Check |
|------|-------|
| Registration | the admin port takes the registration from the operator's pod |
| Conformance | an allowed call works through the proxy and the gateway |
| | a tool outside the caller's list is refused, and hidden from `tools/list` |
| | `tools/list` names each tool's server in `_meta` (it survives the proxy) |
| | no token, a garbage token, a token for another audience: 401 |
| | an unexpired token works |
| | the 10 minute token read at the start is refused once it has expired (the script waits for it) |
| The line | a direct call to the gateway from an agent's pod, and from another pod beside it, is blocked |
| | the admin port is closed to a pod that is not the operator |
| | `search_tools` names only the verified caller's tools, also when the client sends the caller header itself |
| | `POST /tools/for-caller` through the proxy lists only the caller's tools, and is 401 without a token |
| Gateway | a request with no token is refused (`GET /tools`, a tool call, `/mcp`), also when it carries a caller header; a caller's token and the operator's admin token are let through; a wrong token is not |
| Sessions | two callers each open an upstream session of their own through the proxy (no pooling), and none is answered as another caller's (no 403) |
| Methods | `resources/list` and `prompts/list` answer with a token and 401 without; `resources/read` serves no file |
| Keys | with the JWKS proxy gone and agentgateway's controller and proxy restarted, a token of the cluster issuer keeps working (the controller keeps the last keys in a ConfigMap), a garbage token and a token signed by an unknown key are 401, and the same token works once the keys return |
| Removal | after the render without a caller, its still-valid token is refused |

The callers sit in their own namespaces, so the run adds one NetworkPolicy of its own (`callers-to-proxy`): the
operator's policy for the proxy admits the proxy's namespace only, and a caller in another namespace needs a policy
written for it.

## Result

The script prints `PASS` or `FAIL` for each check and exits non-zero when a check fails.

## Known failure: the keys-unreachable check

The last section of `run.sh` scales the JWKS proxy to zero, waits for its pod to go, restarts agentgateway's
controller and the proxy, and expects a valid token to be refused. In the run of 2026-12-14 the proxy still
admitted the valid token (HTTP 200 and the tool list), so "a valid token is not admitted while the keys
cannot be read" and "and no tool is listed" fail. Every other check passes. The two checks stay failing until
agentgateway's behaviour with no reachable signing keys is understood: it either keeps keys across a
controller restart or does not refuse without them. The added check that a garbage token is still refused in
that state tells the two apart.
