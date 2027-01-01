---
title: "MCPGateway Guide"
description: "MCPGateway deploys the hub that routes agent tool calls to MCPServers. Agents connect to the gateway, which discovers and manages the matching servers."
weight: 7
---

## Overview

MCPGateway is a Kubemoot CRD that deploys an MCP gateway - the central hub that routes agent tool calls to MCPServers. Agents connect to the gateway (not individual MCPServers), and the gateway discovers and manages connections to all matching MCPServers.

## Architecture

```
Agent Runtime
    │
    │  KUBEMOOT_GATEWAY_ENDPOINT
    ▼
MCPGateway (Deployment + Service)
    │
    ├── MCPServer: kubernetes-mcp  (via label selector)
    ├── MCPServer: nats-mcp        (via label selector)
    ├── MCPServer: github-mcp      (via label selector)
    └── MCPServer: fetch-mcp       (via label selector)
```

The gateway:
1. Discovers MCPServers matching its `mcpServerSelector`
2. Connects to each server's HTTP/SSE endpoint (provided by the mcp-bridge for stdio servers)
3. Performs MCP protocol initialization (initialize → notifications/initialized → tools/list)
4. Aggregates all discovered tools and exposes them to agents
5. Routes tool calls from agents to the correct MCPServer

## The MCP protocol layer

The gateway speaks MCP through the official [MCP Java SDK](https://github.com/modelcontextprotocol/java-sdk), both to the servers it fronts (an SDK client, one session per server) and to the agents that call it (an SDK server). No gateway class builds or parses JSON-RPC messages or holds its own MCP transport: the rule `mcp-gateway-uses-the-sdk` fails a change that does.

The gateway's own endpoint at `/mcp` offers two transports:

| Transport | Requests | Notes |
|-----------|----------|-------|
| Streamable HTTP | `POST`, `GET` and `DELETE` on `/mcp`, the session in the `Mcp-Session-Id` header | The default. The operator points the gateway's tool route (agentgateway) at it |
| SSE | `GET /mcp` with no session id, then `POST /mcp/messages?sessionId=...` | Served while a client still speaks it; the SDK deprecates it |

### Removing SSE

Both SSE classes are Spring AI classes deprecated for removal: the gateway's server side (`WebMvcSseServerTransportProvider`, served beside Streamable HTTP) and its client side (`WebFluxSseClientTransport`, wrapped by `ObservedSseTransport` to learn that a stream ended, for the mcp-bridge, which still speaks only SSE). Retire the server side once agentgateway and every agent-runtime reach the gateway over Streamable HTTP (the operator's default Backend already does): delete the SSE routes in `McpServerConfig`, the `Sse` wrapper in `BoundTransports` and the SSE tests. Retire the client side once the mcp-bridge serves Streamable HTTP: delete `ObservedSseTransport` and the SSE branch of `McpClientManager.newClient`, so a stdio server is reached as any other. `ObservedSseTransportTest` fails, naming the hook, if a Spring AI bump changes the one hook the wrapper overrides, so a bump never breaks it silently.

What the SDK does not do stays the gateway's, and is kept in front of the SDK's transports: who may reach the endpoint and whose each session is, the per-person credentials and tool lists, the argument rules, the result size limit, the description overrides, the tool search and the name prefixes where two servers offer one tool name.

## Admin API access

The `kubemoot` gateway serves two ports.

| Port | Serves | Who can call it |
|------|--------|-----------------|
| Tool port (`spec.port`, 8080) | Tool calls, the MCP endpoints, and the read-only tool lists `GET /admin/tools`, `GET /admin/servers/{id}/tools` and `GET /admin/search/tools` | A verified caller of this gateway, or the operator: see [Who may call the tool port](#who-may-call-the-tool-port) |
| Admin port (8081) | Registration and removal of MCP servers (`POST /admin/servers`, `DELETE /admin/servers/{id}`), the server list, the feedback scrape (`/admin/feedback`), and the digest of the loaded callers list (`/admin/callers/revision`) | The operator only |

`/mcp/messages` is on the tool port: tool calls are the crew's normal path. Admin paths are normalized before they are matched (decoded, slashes collapsed, path parameters and trailing slash removed), and ambiguous encodings are refused with 400.

An external MCP server's API key travels in a registration, so the registration routes are not served on the tool port at all (they answer 404 there). On the admin port every request needs `Authorization: Bearer <token>`; a missing or wrong token gets 401, and the token is compared in constant time and never logged.

The operator generates the token, one per MCPGateway:

- It creates the Secret `<gateway>-admin-token` (key `token`, 32 random bytes) the first time it reconciles the gateway, owned by the MCPGateway, and reuses it on every later reconcile. Deleting the MCPGateway deletes the Secret.
- The Secret is mounted into the gateway as `MCP_GATEWAY_ADMIN_TOKEN` (with `MCP_GATEWAY_ADMIN_PORT`), and the operator presents it on every registration, removal and feedback call.
- The operator also creates a NetworkPolicy `<gateway>-admin` that admits the tool port to the crew's callers (see [Who may call a gateway](../../concepts/network-policies/#who-may-call-a-gateway)) and the admin port to the operator pod only. Enforcement needs a CNI that implements NetworkPolicy; the tokens protect both ports either way.

To rotate the token, delete the Secret: the operator creates a new one, and because a short fingerprint of the token (never the token) sits on the pod template as an annotation, the gateway pods roll onto it. The operator sends no registration request while it cannot read the token, and retries. If you set `spec.port` to 8081, the admin port moves to 8082.

Existing gateways need no action. On the first reconcile after the operator upgrade, the operator adds the Secret, the NetworkPolicy, the admin port on the Deployment and Service, and the gateway pods roll to the image that serves the admin port. Run the operator and the gateway image from the same release; an older gateway image does not serve the admin port, so registration fails until it is replaced. The ContextForge implementation keeps its own single port and `adminAPISecretRef` token. It has no `redisURL`, and an apply that sets it is refused by strict field validation; remove it before upgrading, see [Upgrading to the removed Redis fields](../../introduction/installation/#upgrading-to-the-removed-redis-fields).

## Who may call the tool port

The gateway verifies who sends every request to its tool port: the REST routes (`GET /tools`, `POST /tools/for-caller`, `POST /tools/{name}/call`), the MCP endpoints (`/mcp`, `/mcp/messages` and its stream) and the read routes under `/admin/`. Only the health and info probes are served without a token. No setting turns the check off, and it is the same in demo and production install modes, with or without the tool authorization proxy, and on a CNI that does or does not enforce NetworkPolicy. It applies to the `kubemoot` implementation.

### What a caller sends

`Authorization: Bearer <token>`, where the token is the caller's ServiceAccount token projected for the audience `kubemoot-mcp-gateway`. The operator mounts it in every agent pod and harness sidecar of a namespace whose gateway is a Kubemoot gateway, and sets `KUBEMOOT_GATEWAY_TOKEN_FILE` to its path. The kubelet renews the file in place, so a caller reads it for each request. The gateway verifies the token with a Kubernetes TokenReview, so a deleted account or pod is refused. It remembers an accepted token for at most 60 seconds (keyed by a hash of it, never past its expiry) and a refused one for 5 seconds. At most 32 reviews run at once; a request past that is refused with 503. The operator gives the gateway's ServiceAccount one ClusterRole, `kubemoot:mcp-gateway:<namespace>:<gateway>`, with `create` on `tokenreviews` and nothing else, and removes it with the MCPGateway.

A header never says who the caller is, `x-kubemoot-caller` included.

The operator presents the gateway's admin token instead, and is not held to a tool list or a folder.

### Who is a caller

The operator writes the ConfigMap `<gateway>-callers` in every install, and the gateway reads it again when it changes (the kubelet takes about a minute to update a mounted ConfigMap, so a new caller is refused until then). Its callers are:

- the crew's agent account, `<crew>-agents`, with the union of its agents' tools. Agents of one crew share the account, so the gateway does not tell them apart; the agent runtime holds each to its own list. An agent that runs as the namespace's `default` account is never a caller;
- each MCPServer that names gateway tools in `spec.callsTools`, with exactly those tools.

An explicit `serviceAccountName` on an Agent or an MCPServer makes that account of the same namespace a caller: an Agent's with its tools, an MCPServer's with the tools in its `callsTools`. Every pod that runs as the account and presents its token is admitted as that caller.

The gateway's own tools, `search_tools` and `load_tools`, are every agent's. A calling server uses one only when its `callsTools` names it.

A tool outside the caller's list is refused on every call path, and a tool list holds only the caller's tools. The operator takes tool names from the status of the MCPServers that are Ready, so a server that is not Ready grants nothing until it is.

### A tool server that calls the gateway

A tool server that calls back into its gateway declares the tools it calls:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: MCPServer
metadata:
  name: search
spec:
  image: example.test/search:1
  callsTools:
    - library/search_books
```

The operator then gives the server's pod an account of its own (`<name>-caller`, unless `spec.serviceAccountName` names one, which may not be `default`), mounts the token, sets `KUBEMOOT_GATEWAY_TOKEN_FILE`, labels the pod `kubemoot.ai/gateway-caller` so the network policy admits it, and lists the account with those tools. The program sends the token itself. A calling server with `spec.egress` also gets an egress rule to the gateway.

A calling server needs an account of its own: one no agent uses and no other calling server names, because a token says which account presents it and nothing more. When `serviceAccountName` names an agent's account (such as `<crew>-agents`), or two calling servers name one account (another's `<name>-caller` included), the operator leaves `callsTools` of each such server unhonored: no token, no label and no entry of its own, and the MCPServer's condition `GatewayCallerAccepted` is `False` and says so.

A server's running pod keeps its token until the rollout replaces it: an account that calling servers come to share leaves the callers list, so the gateway refuses that token, while an account an agent takes up stays listed with the agents' tools, so that pod is admitted with them until it is gone.

A calling server names discussion folders of its own crew only: the crew of its `kubemoot.ai/nats-crew` annotation or `kubemoot.ai/crew` label, else the namespace's only Crew. With no crew, or a crew with no agent, it has no folder.

`callsTools` cannot be set with `externalEndpoint`, which has no pod, or with `isolatedExecution`, whose pod is kept off the gateway.

### The discussion folder a call names

A tool of a server that reads or writes the crew's workspace (the `workspaceAccess` image, or a server with a bus connection that reads the workspace) must be told which discussion it serves, in `_meta.workspacePrefix` as `namespace/crew/thread/` (`nocrew` for an agent in no crew). The namespace must be the caller's own, taken from its verified token, and the crew one the caller belongs to. A call of such a tool with no prefix is refused, and so is any call that names another namespace's or crew's folder. The agent runtime and the sidecar send it.

The gateway does not bind a call to the exact thread: a caller of the crew may name any thread of its own crew.

### Refusals

| Status | When |
|--------|------|
| 401 | No token, or a token that is not valid for this gateway (wrong audience, expired, deleted account or pod) |
| 403 | The account is not a caller of this gateway, the tool is not in its list, or the folder is not its own |
| 503 | The gateway cannot decide: the API server cannot be asked, or the callers list is not there yet |

A refusal by the caller rules in this table is one sentence that starts with `refused: `, says why and holds no token. Over HTTP the status carries it in a JSON body (`Content-Type: application/json`) with the single key `error`, and a 401 for the caller's token also carries `WWW-Authenticate: Bearer`:

```json
{"error": "refused: the request carries no ServiceAccount token (Authorization: Bearer); a caller presents a token projected for the audience kubemoot-mcp-gateway"}
```

A refused `tools/call` on the MCP endpoint is not an HTTP error: it is a tool result with `isError: true` whose text is that sentence, which reaches the agent as a tool error. A request is not retried.

A calling server recognizes such a refusal over HTTP by the status and the `refused: ` prefix, and on the MCP endpoint by `isError: true` and the prefix; the rest of the sentence is for people and agents to read, not to parse. Other rejections have no such prefix or body: an MCP session opened by another caller (a plain-text 403, see [The Java gateway behind the proxy](#the-java-gateway-behind-the-proxy)) and a tool call that breaks an argument rule (a tool error with the rule's own message).

On upgrade, the operator re-renders agent pods so they mount the token, which rolls them. Until a pod has rolled, its requests are refused with 401. Run the operator, the gateway, the agent runtime and the sidecar images from the same release.

## Implementations

| Implementation | Description |
|---------------|-------------|
| `kubemoot` (default) | Kubemoot's native gateway (Java/Spring WebFlux) |
| `contextforge` | IBM ContextForge MCP Gateway (legacy) |
| `microsoft` | Microsoft MCP Gateway |
| `docker` | Docker MCP Gateway |

The reference deployment uses the `kubemoot` implementation. The gateway image comes from KubemootConfig (`spec.images.mcpGateway`).

## Spec Reference

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `implementation` | enum | `kubemoot` | Gateway implementation to deploy |
| `mcpServerSelector` | LabelSelector | | Selects MCPServers to register (all in namespace if empty) |
| `coreServerSelector` | LabelSelector | | Also registers the core MCP servers this selects; unset registers none, empty registers all |
| `logLevel` | enum | `INFO` | Gateway log level: `DEBUG`, `INFO`, `WARN` |
| `port` | int32 | 8080 | Gateway service port |
| `replicas` | int32 | 1 | Number of gateway instances |
| `auth` | MCPGatewayAuth | | Authentication configuration |
| `adminUI` | bool | `true` | Enable admin interface; unset means enabled, an explicit `false` turns it off |
| `resources` | ResourceRequirements | | CPU/memory requests and limits |
| `imagePullSecrets` | []LocalObjectReference | | Image pull secrets |
| `registries` | MCPRegistriesConfig | | External MCP registry sources |
| `toolIndex` | ToolIndexConfig | | Vector store for semantic tool search |
| `metaTools` | MetaToolsConfig | | Discovery meta-tools (search_tools, load_tools) |
| `credentialPolicies` | []CredentialPolicy | | Credentials for dynamically discovered MCPs |
| `qualityPolicyRef` | string | | MCPQualityPolicy for filtering discovered MCPs |
| `catalogRefs` | []string | | MCPCatalog resources for server discovery |

The `kubemoot` gateway logs each tool call at INFO (`ToolController`, "Tool call request") and a server registration at INFO only when it is new or changed, so `kubectl logs` keeps hours of tool calls and confirms tool use. Set `logLevel: DEBUG` on one gateway to see every re-registration; no rebuild is needed.

### MCPGatewayAuth

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `enabled` | bool | `false` | Require authentication |
| `type` | enum | `none` | Auth type: `jwt`, `basic`, `none` |
| `jwtSecretRef` | string | | Secret with JWT signing key |
| `basicAuth` | BasicAuthConfig | | Basic auth credentials |

### MetaToolsConfig

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `enabled` | bool | `false` | Enable search_tools and load_tools meta-tools |
| `maxResultsPerSearch` | int | 10 | Max results from search_tools |
| `discovery` | DiscoveryConfig | | On-demand tool discovery: `enabled`, and `crewRef` (the crew asked, through its Moot's door; required while enabled). See [Asking a crew](#asking-a-crew) |

### CredentialPolicy

Credential policies define how dynamically discovered MCP servers get authentication. First matching policy wins. Explicit MCPServer CRs always take priority.

| Field | Type | Description |
|-------|------|-------------|
| `categories` | []string | Categories this policy applies to (use `["*"]` as catch-all) |
| `transport` | enum | Override transport protocol for matched servers |
| `serviceAccountName` | string | K8s service account for RBAC |
| `secretRef` | string | Secret for env vars |
| `secretVolumes` | []SecretVolume | Secrets mounted as files |
| `emptyDirVolumes` | []EmptyDirVolume | EmptyDir volumes |

## Status

| Field | Type | Description |
|-------|------|-------------|
| `phase` | string | `Pending`, `Deploying`, `Indexing`, `Ready`, `Error` |
| `ready` | bool | Gateway accepting connections |
| `endpoint` | string | Gateway service URL |
| `adminEndpoint` | string | Admin API URL on the admin port (if enabled); reachable by the operator only, it needs the bearer token and is not browser-reachable |
| `registeredServers` | int | Count of registered MCPServers |
| `mcpServers` | []string | Names of registered servers |
| `toolIndex` | ToolIndexStatus | Tool index readiness and count |
| `catalogSync` | CatalogSyncStatus | Catalog sync progress |

A Kubemoot gateway is `Ready` only when its replicas are ready and it holds the callers list the operator last wrote. The operator reads the held list's digest from `GET /admin/callers/revision` on the admin port; while the digest differs, which is usual for a minute or so after a change, `phase` is `Deploying` and `message` says the gateway has not yet loaded the current callers list. The operator asks through the gateway's Service, so with more than one replica the check sees one of them. A gateway image without that route is reported `Ready` from its replicas alone.

## Server Selection

The gateway discovers MCPServers via `mcpServerSelector`. The most common pattern uses Helm release labels:

```yaml
spec:
  mcpServerSelector:
    matchLabels:
      app.kubernetes.io/instance: homelab-pilot
```

This selects all MCPServers deployed by the same Helm release. MCPServers must also have `registry.enabled: true` (the default).

If `mcpServerSelector` is empty, all MCPServers in the namespace are registered.

### Core MCP servers

Core MCP servers run once, in the operator's namespace, and any crew can use them
instead of running its own copy. A server is offered to crews when it carries the label
`kubemoot.ai/core-mcp: "true"`; other servers in the operator's namespace stay private.
A gateway registers the offered servers that its `coreServerSelector` matches:

```yaml
spec:
  mcpServerSelector:
    matchLabels:
      kubemoot.ai/crew: my-crew
  coreServerSelector: {}          # every offered core server
```

or only some of them:

```yaml
  coreServerSelector:
    matchLabels:
      kubemoot.ai/tools: accelerators
```

Things to know:

- **Names are shared.** The gateway registers a server by its bare name, so a server in
  the gateway's own namespace with the same name as a core server takes precedence.
  When that changes (the crew adds or removes a server of that name), the gateway
  registers the name again at the new endpoint. Give core servers names crews will not
  reuse.
- **The opt-in is the access boundary.** Anyone who can create an MCPGateway can select
  any server labeled `kubemoot.ai/core-mcp: "true"`; nothing else limits it. Label only
  servers every crew may use.
- **No credentials cross namespaces.** A core server with `registry.authSecretRef` is
  not offered to crews, since its secret lives in the operator's namespace.
- A gateway in the operator's namespace already sees those servers through
  `mcpServerSelector`.
- The gateway reaches a core server by its cluster address, so a network policy that
  isolates the operator's namespace must allow crew gateways in.

## MCP Protocol Initialization

The gateway must complete the MCP protocol handshake before tools are available:

1. The SDK client sends `initialize` to the MCPServer (over its streamable HTTP endpoint, or the bridge's SSE endpoint for a stdio server)
2. Server responds with capabilities
3. Gateway sends `notifications/initialized` notification
4. Gateway sends `tools/list` to discover available tools

For stdio/bridge transport, the gateway uses fire-and-forget initialization: send initialize, wait 500ms, send notifications/initialized, wait 500ms, then discover tools. A retry (2s delay) runs if 0 tools are found initially.

## Tool List Changes

A server's tools can change while its URL stays the same: its pod is replaced with new arguments (for example `--toolsets=core,config,helm` adds `helm_list`), its container restarts with a new image, or the server changes its tools at runtime. The gateway lists the tools again when one of these states shows:

| Signal | What the gateway does |
|--------|-----------------------|
| A stdio (bridge) server sends `notifications/tools/list_changed` on its SSE stream | Lists the tools again on the open session. The gateway does not hold a listening stream to streamable HTTP servers, so for them the signals below apply |
| The MCP server process restarts inside its pod | The mcp-bridge sends `notifications/tools/list_changed` to its SSE clients once the new process has completed its handshake, which re-lists as above |
| The SSE stream to the server ends (the pod was replaced or went away) | Marks the server `DISCONNECTED`; the next tool call or operator re-registration opens a new session and lists the tools on it |
| A streamable HTTP server answers `400`, `401` or `404` for the session, or `500` on a session the gateway holds | Opens a new session and lists the tools on it. The call is sent again after `400`, `401` or `404` (the call did not run); after `500` only a listing (`tools/list`, which changes nothing) is sent again, and a `tools/call` returns the error without being sent again |
| The operator re-registers a server that is `DISCONNECTED`, `ERROR`, or has no tools | Connects again and lists the tools. A burst of re-registrations starts one connect |
| The operator re-registers a connected server whose list is older than `mcp.gateway.tool-list-max-age` (default `10m`) | Lists the tools again. This is a safety net for a change that none of the signals above reported |

A re-list that returns no tools, or fails, keeps the tools already known (a replacement server may still be starting) and marks the server `ERROR`, so the next re-registration connects again. When several re-lists overlap, only the most recently started one updates the list. `GET /admin/tools` and `GET /admin/servers/{id}/tools` always serve the latest list.

The operator registers a server when it becomes ready, and again every minute. A gateway that cannot be connected to yet, such as one that has just started, is tried again after two seconds, then at growing intervals of up to a minute.

Agents read `GET /admin/tools` when they start and again before an evaluation once their copy is older than 60 seconds (10 seconds while it is empty). A tool that is added, removed, or given a new description or input schema reaches running agents that way, without restarting them.

## Reconnects and backoff

A server is `CONNECTING`, `CONNECTED`, or `ERROR`. A server whose first connect failed, whose connection dropped, or whose session was lost is connected again by the next call that needs it; every call that arrives meanwhile waits for the same connect. The gateway does not need a restart, and the operator does not need to register the server again.

After a failed connect the gateway holds back the next call-started connect by a backoff that doubles with each consecutive failure and ends when a connect succeeds. A call inside the backoff returns `Server not reachable` with the reason of the last failure and the time until the gateway connects again, and does not try the server. The backoff limits how often a down server is tried; the next call after it connects.

| Property | Default | Meaning |
|----------|---------|---------|
| `mcp.gateway.reconnect.initial-backoff` | `1s` | Backoff after the first failed connect |
| `mcp.gateway.reconnect.max-backoff` | `30s` | The backoff stops doubling here |

`GET /admin/servers` and `GET /admin/servers/{id}` show the state of each server: `status`, `statusReason` (why the last connect failed, kept while the gateway reconnects and cleared once the server is `CONNECTED`), `failedConnects` (failures in a row) and `nextConnectAt` (when a call may connect again).

When a streamable HTTP server answers a call on a session the gateway holds with `404` (the MCP transport's answer for an unknown session), `400`, or `401`, the call did not run: the gateway opens a new session and sends the call once more. A `500` is what an MCP gateway in front of a restarted server answers instead of `404`. It does not say whether the call ran, so the gateway opens a new session for the next call and sends again only a listing of its tools; a `tools/call` returns the error to the caller and is never sent twice. A second failure is returned to the caller.

## Tool Argument Rules

A model sometimes sends an argument the tool server will always refuse, and a description alone does not stop it: the server rejects the call, the agent retries the same shape, and the question goes unanswered. A parameter override on the MCPServer can carry `rules`, each a regular expression and the message the model should get back (see [ToolOverride](../mcpserver-guide/#tooloverride)). Before the gateway forwards a `tools/call`, it searches the call's argument for each rule of that parameter, in order. The first match ends the call: the gateway answers with a tool error (`isError: true`) whose text is the rule's message, and the tool server never sees the call.

- A pattern is searched anywhere in the argument. Anchor it with `^` and `$` to match all of it.
- A top-level string, number or boolean is checked, a number or boolean by its text (`100`, `true`; a whole number sent as `100.0` reads `100.0`). An absent or empty argument, an object and an array never match, and strings inside them are not scanned; the tool server's own validation still answers for them.
- The check runs on what the model sent.
- It runs where the gateway forwards the call, so every route into a tool server (the MCP endpoint and `POST /tools/{name}/call`) is covered by the one evaluator.
- The gateway matches with RE2 (the re2j library), the dialect the operator validates when the MCPServer is written, so a pattern the operator accepted always compiles and matching time is linear in the argument (no catastrophic backtracking). If a rule still cannot be used (a gateway registered directly with a bad pattern), it fails closed: it refuses every string, number and boolean value of its parameter with its own message, is logged at error, and is counted in the `mcpgateway.argument_rules.invalid` metric. The server and its other tools keep working.
- Several parameters with rules are checked in the order the override lists them; the first rule that matches answers.
- A rule for a parameter the server's schema does not list still applies, because it is checked against the arguments sent.
- The refusal is logged at info with the tool name only; the gateway does not log argument values.

Write the message in ADL and name the call that works instead, so the next attempt differs from the first.

## Tools are keyed by server and name

The gateway keeps each server's tools under the server's name and routes a `tools/call` by that pair, never by the tool name alone.

- `POST /tools/{name}/call` takes an optional `server`, the registered name of the MCPServer, next to `arguments`. The call goes to that server only; a server that does not offer the tool answers `Tool not found`. Without `server`, the tool must be offered by exactly one server. A name several servers offer is refused with an error that lists them, and no server is called.
- The MCP endpoint lists a tool under its own name, except that a name two servers offer is listed as `<server>__<tool>` for each. A `tools/call` takes either form: a bare name one server offers, or `<server>__<tool>`. The gateway sends the server the tool's own name, without the prefix. A bare name several servers offer is refused (`-32602`).
- `GET /admin/tools` lists every tool with its `serverName`. The operator reads it on each reconcile and records each registered server's tool names in the MCPServer's `status.tools`, which an Agent's `ToolsResolved` condition is computed from.

A caller that has several servers offering one tool name must name the server. The agent runtime does: an Agent's `enabledTools` entry `server/tool` becomes a call that names that server.

## Request metadata (_meta)

MCP's `tools/call` carries per-request metadata in `params._meta`. The gateway forwards only the four keys listed below, on every route into a tool server: the MCP endpoint reads them from the `_meta` the caller sent, and `POST /tools/{name}/call` takes an optional `_meta` object next to `arguments`. It re-validates each value (`timeZone` must be a known IANA zone id of at most 64 characters, `localDateTime` an ISO local date-time with a four-digit year and no offset, `requestDate` an ISO date, `workspacePrefix` three plain name parts and a closing slash of at most 512 characters) and drops every other key and every value that fails its check, so a caller cannot pass other fields to a tool through `_meta`. A call with nothing left to forward carries no `_meta`. The gateway does not add values.

The gateway also reads `conversationId` and `principalId` for its own use and never forwards them unless the server asks; see [Calls with the asking person's own credential](#calls-with-the-asking-persons-own-credential).

Agents use it to give a tool the requester's date and time zone, and to give the tools that read a discussion's stored results the thread they run in:

| `_meta` key | Value |
|-------------|-------|
| `timeZone` | the requester's IANA time zone, such as `America/Los_Angeles` |
| `localDateTime` | the requester's local date and time, ISO 8601 without an offset |
| `requestDate` | the requester's date, `YYYY-MM-DD` |
| `workspacePrefix` | the key prefix of the discussion thread, `{namespace}/{crew}/{threadId}/`. The agent runtime sends it only to `workspace_query`, `workspace_list` and `workspace_describe`, the `artifact_*` tools and `execute_code`; the artifact tools resolve a short key such as `k8s-workloads/002-resources_list` inside that thread and refuse a key of another thread, see [Short keys](../../concepts/workspace/#short-keys) |

On a discussion's tool calls `timeZone` and `requestDate` are always present (the asker's zone, else the crew's default zone, else UTC, and the date fixed in it when the question arrived); `localDateTime` is present only when the requester's client sent it and never drives the date; `workspacePrefix` only inside a discussion. A tool that needs "today" should read it from here and not from its own clock; see [Read the requester's date in a tool](../../user-guides/onboard-mcp-tools/#read-the-requesters-date-in-a-tool).

## Calls with the asking person's own credential

By default a server is called with the one credential it was registered with (`registry.authSecretRef`), whoever asked. A server that must be called as the person who asked, such as a library that bills or entitles each person, is registered with `callerCredential` instead. The default is `mode: Off`, which changes nothing.

The gateway reads the registration field on `POST /admin/servers`. The operator fills it from the MCPServer's [`registry.callerCredential`](../mcpserver-guide/#calls-with-the-asking-persons-own-token) and sets up the broker for a gateway that fronts such a server: a ServiceAccount of its own named `<gateway>-credential-broker`, a projected token for the audience `kubemoot-credential-broker` mounted at `/var/run/secrets/kubemoot/credential-broker/token`, and `CREDENTIAL_BROKER_URL` set to the lease port of the namespace's Moot door when it keeps tokens (`http://moot-door.<namespace>.svc:8081`). Nothing is added to a gateway whose servers are all in mode `Off`.

| `callerCredential` field | Default | Description |
|--------------------------|---------|-------------|
| `mode` | `Off` | `Off` uses the server's registered credential. `Required` calls the server with the asking person's token |
| `verifier` | | The name of the verifier that vouched for the person, sent with the lease request. A DNS label. Exactly one of `verifier` and `account` is set in mode `Required` |
| `account` | | The name of a crew's connected account whose token the person's call carries, in place of `verifier`. A DNS label. See [A connected account's token](#a-connected-accounts-token) |
| `leaseUrl` | | The broker's lease endpoint for this server. It must have the same scheme, host and port as `mcp.gateway.credential-broker.url` (environment `CREDENTIAL_BROKER_URL`), because the gateway's own token goes only to that broker; any other address is refused as "sign-in unavailable". Empty uses that broker plus `/internal/v1/lease` |
| `onForbidden` | none | Endpoints tried in order, with the same token, when the server's own endpoint answers 403 or 401 to the asker. At most four. Each must be https, because it receives the person's token; plain http is accepted only for `localhost`, `127.0.0.0/8` and `::1`, and any other registration is refused |
| `relayContext` | `false` | Keep `conversationId` and `principalId` in the `_meta` forwarded to the server, for a tool server that calls back through the gateway. Off removes them. It applies in mode `Off` as well: the call keeps the server's registered credential and carries only the two ids, so a server that reaches a per-person server through the gateway can name the person; no token is leased or forwarded |
| `accountName` | the verifier or account name | How a refusal names the account to connect |
| `toolRequirements` | none | For a server that lists every tool to everyone: each entry `{tool, scopes}` hides the tool from a person whose connected account was not granted every listed scope. Needs `account`. See [Tools listed per person](#tools-listed-per-person) |

Mode `Required` needs transport `http` (streamable HTTP); a registration with another transport is refused. The call goes to the same endpoint as every other call to the server.

### How a call is made in mode Required

1. The agent runtime puts `conversationId` and `principalId` in the call's `_meta`. They are ids, never a token. The gateway reads them from `_meta` only: an `arguments` object that holds keys with those names is ignored, because the model sets `arguments` and the runtime sets `_meta`. The two keys are removed before the call is forwarded (unless `relayContext` is on). A call with no valid ids is refused without any request upstream.
2. The gateway asks the credential broker for the person's token with `POST /internal/v1/lease` and `{conversationId, principalId, verifier}`. It proves who it is with its projected ServiceAccount token as bearer, read from `mcp.gateway.credential-broker.token-file` on every lease (the kubelet rotates it). The broker answers `{token, expiresAt}`, or 404 (no grant), 403 (the principal does not own the grant) or 410 (expired).
3. The gateway opens a session on the server, makes the one call with `Authorization: Bearer <token>`, closes the session and drops the token. It caches nothing: the next call leases again. Redirects are not followed, so the token only goes to the endpoints named in the registration.
4. The server's `authSecretRef` is used to list tools at registration and is never sent on a `tools/call` in this mode.

When the server's endpoint answers 403, or 401 (a service with one sign-in issuer per endpoint rejects a token another of its issuers signed), the gateway makes the same call on each `onForbidden` endpoint in turn, with the same token. A fallback endpoint that does not know the tool does not hide the refusal: if every endpoint refuses or does not know the tool, the tool result is the first refusal's own text, followed by a sentence that the person's account does not include the tool. For a library that offers a deep tool to some members and a search tool to every member, list the deep endpoint as the server and the search endpoint in `onForbidden`. When every endpoint answers 401, the tool result is that the service rejected the sign-in, with the HTTP status and the endpoint host and path of the last rejection.

### A connected account's token

A server registered with `account` takes the token the person connected at an outside service (see [connected accounts](../connected-accounts/)). The gateway keeps the same lease call, to the same address, and changes only what it sends and what it checks:

1. The lease request is `{conversationId, principalId, account}`, with no `verifier`. The crew's discussion gateway finds the person from the conversation's owner record and refuses (404 `NO_GRANT`) unless `principalId`, the keyed id the agent runtime put in the call's `_meta` and the owner record holds, is that owner; knowing a conversation id is not enough. It then asks the liaison's account broker for the owner's token, and never uses the caller's claim in the owner's place.
2. The answer is `{token, expiresAt, tokenHosts}`. A lease with no `tokenHosts` is refused, because a token with nowhere to go is of no use.
3. The gateway sends the token only to an `https` address whose host is exactly one of `tokenHosts` (compared without regard to case). A declared entry is a bare host, which allows port 443 only (what an address with no port means); the Crew's `tokenHosts` takes no port, so no other port can be declared. The path is not checked. The server's own endpoint and each `onForbidden` endpoint are checked one at a time; an endpoint off the list is not called at all and sees nothing. Plain `http` is refused even for a listed host, including `localhost`, and a redirect is never followed, so the token goes only to the address it was sent to.
4. The token is used for the one call and dropped, as in mode `Required` with a verifier. It is leased again on the next call, so a refresh the broker made is used at once and a disconnect takes effect on the next call.

A refusal is a tool result that names the account (`accountName`, else the account's name):

| Lease answer | Tool result |
|--------------|-------------|
| 404 `NO_GRANT` (not connected, or the conversation has no connected person) | This tool uses the asking person's own account and none is connected for this question. Connect your account and ask again |
| 409 `NEEDS_RECONNECT` (the service no longer honors the connection) | Your connection no longer works. Connect your account again and ask again |
| 410 `EXPIRED` | Your sign-in expired. Sign in again and ask again |
| 503, or no answer | Sign-in is unavailable right now. Ask again |
| An endpoint off `tokenHosts` | This server is not on a host your account may be used at, so it was not called |

Nothing falls back to the server's registered credential, and every failure refuses.

### Tools listed per person

The shared tool list (`GET /admin/tools`, `GET /tools`) is what the gateway read at registration with the server's own credential. For a server in mode `Required` that list does not say which tools a given person may use, so each of its tools is marked `perPerson: true`, and the gateway lists per person instead:

`POST /tools/for-caller` with `{conversationId, principalId}` answers with the tools that person may use, in the shape of `GET /tools`. For every server that is not in mode `Required` it lists as before. For a server in mode `Required`, the gateway:

1. leases the person's token (the broker answers only for the conversation's real owner, so a pair it does not vouch for gets no token and no tools; the ids in the body are never trusted on their own);
2. sends `tools/list` to the server with that token, trying each `onForbidden` endpoint on a 401 or 403 as a call does, and takes the first list it is given;
3. keeps the tools of the registered list whose names the server returned, with the gateway's description overrides, less any tool in `toolRequirements` whose scopes the person's connection lacks.

A person with no token, or whom every endpoint refuses, gets none of that server's tools, or the fallback endpoint's tools when one answers. The shared list is never the answer for a person. A server error is not a refusal: the person keeps their earlier answer for up to twice the time below, and with none, gets nothing from that server.

`GET /tools`, `GET /admin/tools`, the MCP endpoint's `tools/list` and the `load_tools` meta-tool are the shared list, the same for every caller: they name a `perPerson` tool without saying whether anyone may use it. An agent that serves a person uses `POST /tools/for-caller`.

For an install whose O'Reilly sign-in covers Search and not Expert, the person's list is the Search tools only: the Expert tools are absent from the turn rather than offered and refused.

The answer is kept in memory per server and principal id (the keyed hash, never a token). It is refreshed in the background once half the time has passed, dropped at the time, dropped when the person's token changes or the broker says the connection ended, and dropped when the server is unregistered or its `callerCredential` changes. A request always leases first, so a cached answer goes only to the person it was made for.

| Property | Default | Meaning |
|----------|---------|---------|
| `mcp.gateway.person-tools.ttl` | `5m` | How long a person's answer for a server is kept |
| `mcp.gateway.person-tools.max-entries` | `1000` | The most answers kept; those past their time go first, then the oldest |

`toolRequirements` is for a server that cannot answer per person. The scopes are the OAuth scopes the person granted when they connected the account (the connected-accounts broker reports them with the lease); a connection with no scopes known meets no requirement, so the tool is hidden. They record what the person agreed to, which is the entitlement signal only when the service issues a scope for it.

### What the agent sees when there is no token

Every failure is a tool result the agent can report. None is an exception, and none falls back to the server's registered credential.

| Situation | Tool result |
|-----------|-------------|
| No grant, or the principal does not own it | This tool uses the asking person's own account and none is connected for this question. Connect your account and ask again |
| The grant expired (410, or an `expiresAt` in the past) | Your sign-in expired. Sign in again and ask again |
| The broker or the gateway's ServiceAccount token file is unreachable | Sign-in is unavailable right now. Ask again |
| Every endpoint answers 401 to the token | The service rejected your sign-in (HTTP 401 at the last endpoint tried). Connect your account again and ask again. A 401 at the server's own endpoint moves to each `onForbidden` endpoint first |
| Every endpoint answers 403 | The server's refusal text, bounded to 300 characters |

### Not built yet

- On an upstream 401 the gateway does not yet tell the broker (`POST /internal/v1/lease/rejected`) to drop the grant, so later calls in the turn lease and try again.
- The gateway does not remember that a person's account was refused on the server's own endpoint, so each call pays the refused request before the fallback.
- Tool listing for a server with no registered credential is not lazy yet.

### Where the token appears

Nowhere except the one upstream request. It is not in a log line, an exception message, a trace attribute or a `toString`, and the lease response is read as bytes so that a codec cannot log it at TRACE. Refusal text from the server is scrubbed of the token before it is returned. The gateway's own ServiceAccount token is handled the same way. A pod that reads the gateway's memory could still see a token in flight, so keep the tokens short lived, as the broker does.

| Property | Default | Meaning |
|----------|---------|---------|
| `mcp.gateway.credential-broker.url` | empty | The broker's base address; set from `CREDENTIAL_BROKER_URL` |
| `mcp.gateway.credential-broker.token-file` | `/var/run/secrets/kubemoot/credential-broker/token` | The projected ServiceAccount token the gateway presents |
| `mcp.gateway.credential-broker.timeout` | `3s` | How long a lease may take |
| `mcp.gateway.credential-broker.call-timeout` | `2m` | Safety net for one upstream call made with a person's token |

## Per-call tool authorization

Per-call tool authorization puts a second check in front of the gateway's own (see [Who may call the tool port](#who-may-call-the-tool-port)). Kubemoot adopts [agentgateway](https://agentgateway.dev) (Linux Foundation, Apache-2.0) as the proxy that checks every tool call, and the operator renders its objects from the declarations you already write. It is off by default (`toolGateway.enabled: false`).

The two run in a line. agentgateway is in front: it checks the caller's ServiceAccount token and which tools that caller may use. The Java gateway sits behind it as the one MCP backend. It checks the caller's token again, holds the caller to its tool list and folder, and keeps what agentgateway does not do: per-person credentials and tool lists, argument rules, the result limit, description overrides, the tool index and meta-tools, and the collision name prefixes.

### What a call has to pass

An agent calls `/mcp` on the Service `<gateway>-tools` of its namespace with its projected ServiceAccount token. The agent runtime and the sidecar do this when authorization is on: their tool endpoint is that Service, and they read the token from `KUBEMOOT_GATEWAY_TOKEN_FILE` (the mesh contract's `tools.tokenFile`) for each request, because the kubelet renews it in place. The token is for the audience `kubemoot-mcp-gateway`, so it cannot be replayed against the API server or another service. The proxy passes the token on to the Java gateway. With authorization off they call the Java gateway directly, with the same token.

The rules name tools as the Java gateway lists them: a tool's own name, or `server__tool` when two servers offer one name. The operator computes that name in one place (`operator/internal/gateway`, checked against the fixture `testdata/tool-scope.json` that the gateway and the agents read too).

| Call | Answer |
|------|--------|
| A tool on the caller's list | Passes |
| A tool outside the caller's list | Refused, and the tool is not in `tools/list` |
| No token, a garbage token, a token for another audience or another issuer, an expired token | 401 |
| A caller no Agent declares, or whose ServiceAccount was deleted | Refused: the operator drops its rule at the next render, which the deletion starts |
| A gateway with no callers | Every tool is refused: no rule renders as a rule that matches nothing |

Agents and the network policy switch to the proxy only once its objects are applied, that is, when `ToolAuthzReady` is `True`. Until then (including a cluster without agentgateway's CRDs, which also raises a Warning event on the MCPGateway) agents call the Java gateway directly, exactly as with the switch off. A failed apply after the proxy was ready keeps the proxy in force and is retried; it does not send agents back to the unchecked path. Losing agentgateway's CRDs after the proxy was ready fails closed: `ToolAuthzReady` turns `False` with the reason `ProxyLost` and a Warning event, agents stay pointed at the proxy, so their tool calls fail until agentgateway is back. Only turning tool authorization off (`toolGateway.enabled: false`) opens the direct path again. When a namespace has several gateways, the proxy is the one in front of the first gateway of implementation `kubemoot` by name; another implementation's gateway has none.

Refusal reasons appear in the proxy's logs. An agent sees only the status.

### What the operator renders

For each MCPGateway of implementation `kubemoot`, in its namespace and owned by it:

- a Gateway `<gateway>-tools` and an HTTPRoute: the path `/mcp` to the one backend, and `/tools/for-caller` (the REST list of one person's tools) to the Java gateway's Service;
- one AgentgatewayBackend `<gateway>-mcp`: the Java gateway, over Streamable HTTP at `/mcp`;
- one AgentgatewayPolicy that checks the token (Strict mode, the cluster's issuer, the audience, the cluster's signing keys) and sets the header `x-kubemoot-caller` from the verified subject (replacing any value the client sent), and one with a CEL rule for each ServiceAccount that also passes the caller's token on to the Java gateway; one more passes it on to the Java gateway's Service;
- the JWKS proxy: a Deployment bound to the ClusterRole `system:service-account-issuer-discovery`, started with `kubectl proxy` limited to `/openid/`, with resource limits, a restricted security context and an image pinned by digest. The API server serves the signing keys to a caller with a credential only, and agentgateway fetches them without one;
- NetworkPolicies: the JWKS proxy admits the proxy's pods and agentgateway's controller (which is the one that fetches the keys and hands them to the proxy), and the proxy admits the pods of its own namespace. The proxy's pods carry a component label of their own (`tool-proxy`), so the policies written for the Java gateway's pods (its egress to the tool servers, the credential lease port) do not admit the proxy;
- the signing keys are cached, not fetched per call: agentgateway's controller reads them from the JWKS proxy, keeps the last good set in a ConfigMap (`jwks-store-*` in `agentgateway-system`) and hands it to the proxy, refreshing every 5 minutes (the `cacheDuration` default). When the JWKS proxy is unreachable, a restarted controller or proxy still holds the last keys, so a token of the cluster issuer keeps working and a token signed by any other key (or garbage) is refused with 401. A failed refresh is retried every few seconds and keeps the old keys. A key the cluster rotates out is therefore trusted until the next successful refresh;

The proxy's rules and the `<gateway>-callers` list the Java gateway reads are built from the same callers. The caller list is built from the live Agents and the ServiceAccounts of the namespace on every reconcile, and a change of an Agent, a Crew, an MCPServer or a ServiceAccount starts one. An agent's tools are its `enabledTools` and `disabledTools` after the Crew's workspace access. An entry written `server/tool` names its server. A bare name counts on the one server whose status lists the tool; a bare name two servers offer is given to neither, as for the agent itself. The operator takes tool names from the status of the MCPServers that are Ready, so a server that is not Ready yet grants nothing until it is. An empty `enabledTools` is every tool but the disabled ones. Agents of one crew share one ServiceAccount, so each agent is allowed the union of its crew's tools: a tool is allowed to all of them when any of them may call it. Per-agent limits inside a crew are still enforced by the agent runtime alone, not at the gateway. An agent that runs as the namespace's `default` account is never admitted.

The condition `ToolAuthzReady` on the MCPGateway reports the outcome, including a cluster that does not have agentgateway's CRDs.

### The seam

Kubemoot does not name agentgateway outside one package. `operator/internal/gateway` defines the input (gateway, servers, callers with their tools) and the `Renderer` interface; `operator/internal/gateway/agentgateway` is the one renderer. The rule `tool-gateway-behind-seam` fails a change that names agentgateway's API group, its kinds or its Go module anywhere else. A second product (ToolHive, or the Kubernetes SIG's AccessPolicy when it matures) is a second renderer that passes `operator/internal/gateway/gatewaytest`: an allowed call works, a tool outside the list is refused, `tools/list` is filtered, no token, a wrong audience, a wrong issuer and an expired token are refused, a removed caller is refused after the next render, and no callers means no tools.

### Install

The operator chart installs agentgateway (`agentgateway-crds` and `agentgateway`, version v1.8.1, images pinned by digest in the chart's values) as dependencies when `toolGateway.enabled` is true:

```yaml
toolGateway:
  enabled: true
```

The cluster needs the Gateway API CRDs (standard channel, v1) first; agentgateway's chart does not install them. The chart also gives the operator the right to bind that one ClusterRole, `system:service-account-issuer-discovery`, and no other (the `<release>-tool-authz-bind` role), because the manager role holds no bind right. The operator reads the issuer of the cluster's tokens from its own token. Set `toolGateway.issuer` when the issuer is not the one the operator's token carries. agentgateway's resources are v1alpha1, which is why the version is pinned.

### The Java gateway behind the proxy

With authorization on, agents reach the Java gateway through the proxy, and the Java gateway verifies the token the proxy passes on as it does for a direct request. It does not read the caller header. Its callers list is the file named by `mcp.gateway.callers.file` (`MCP_GATEWAY_CALLERS_FILE`). On every request:

- `search_tools` and `load_tools` return only tools the caller may use, and a person's tool list (`POST /tools/for-caller`) and `GET /tools` are cut the same way. A search keeps asking the tool index for more results until the caller has as many allowed ones as it asked for or the index has no more;
- a session is bound to the caller that opened it, over either transport: a request that carries, in the `Mcp-Session-Id` header (Streamable HTTP) or the `sessionId` query parameter (SSE), the id of a session another caller opened is refused with 403, whichever of the two names it. Every id a request carries is checked, so a junk header cannot hide a real session named in the query. A session id the gateway did not bind is never adopted by the first caller that uses it; the SDK answers it 404. A binding lives as long as its SDK session and ends with it, and a delete or a 404 for the id ends it at once;
- a missing or unreadable list admits no account.

The SDK serves both transports as specified, with authorization on or off. Over SSE the `endpoint` event carries a plain URI (`/mcp/messages?sessionId=...`), and a notification gets no reply. Each tool of the gateway's `tools/list` carries `_meta` with `kubemoot.ai/server` and `kubemoot.ai/tool`, so a client that reads only that list knows which server offers a tool and under what name.

The gateway no longer coerces argument types. A tool call's arguments go to the server as the agent sent them, so an agent sees the server's own error for an argument of the wrong type and corrects it.

## Connections to MCP servers

A hosted MCP server's edge closes connections that sit idle, and a request sent on a connection the remote side already closed fails with "Connection reset by peer". The gateway keeps its HTTP connections to MCP servers in one pool that drops a connection before that happens:

| Property | Default | Meaning |
|----------|---------|---------|
| `mcp.gateway.connections.max-idle-time` | `15s` | A connection idle this long is closed and never reused |
| `mcp.gateway.connections.evict-interval` | `10s` | How often the pool looks for connections to close |
| `mcp.gateway.connections.max-life-time` | `5m` | A connection older than this is closed instead of being reused |

Each value must be a positive duration; the gateway refuses to start with the name of the key otherwise.

When a reset still happens on a streamable-http server, the gateway starts the handshake (the SDK's `initialize` and `notifications/initialized`) or the first `tools/list` once more on a new connection, because they read state and change nothing. Servers reached over SSE or stdio are not retried. A second reset in a row fails the connect and marks the server `ERROR`. The gateway never sends `tools/call` again after a reset: the server may have received and run the call before the connection dropped, and a second send would run it twice. The caller gets the error and decides.

## Tool result size limits

A tool result is read whole before it is returned, so two limits cap its size. A tool call result over either limit is never cut or garbled: the caller gets a tool error that names the limit (and the size, when it is known) and tells the agent to ask for less, so the agent and the failure signals see it.

| Where | Setting | Default | Applies to |
|-------|---------|---------|------------|
| Gateway | `mcp.gateway.max-response-size` (environment `MCP_GATEWAY_MAXRESPONSESIZE`) | `4MB` | Every reply the gateway reads from an MCP server over HTTP. A `tools/call` over it returns the tool error; a `tools/list` over it logs an error naming the setting and the server lists no tools. Replies carried on an SSE stream (stdio servers behind the bridge) pass the bridge cap below first |
| mcp-bridge sidecar | `KUBEMOOT_MCP_BRIDGE_MAX_REPLY_BYTES` | `1048576` (1 MiB) | One reply line from a stdio server behind the bridge |

The gateway default covers real results: a Proxmox RRD series for a day is about 0.6 MB, and a Prometheus targets list is over 1 MB. The gateway value must be a positive size of at most 2GB, or the gateway refuses to start and names the key. Each reply being read is held in memory, so size the gateway pod's memory for the limit times the number of concurrent calls. The bridge cap is lower because the sidecar runs in a small memory limit and holds a reply several times while it routes it; raise it only together with the sidecar's memory.

The gateway error reads, for example: `The tool result from proxmox was 600000 bytes, over the gateway limit of 262144 bytes (mcp.gateway.max-response-size) and was not delivered. Ask for less: filter, select specific fields, or request a shorter range.` When the server sends the reply without a declared length, the error says the full size is unknown.

## Example

### Example Gateway

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: MCPGateway
metadata:
  name: example-gateway
spec:
  implementation: kubemoot
  port: 8080
  replicas: 1
  mcpServerSelector:
    matchLabels:
      app.kubernetes.io/instance: homelab-pilot
  adminUI: true
  auth:
    enabled: false
    type: none
```

### Gateway with Tool Index and Meta-Tools

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: MCPGateway
metadata:
  name: gateway-with-search
spec:
  implementation: kubemoot
  mcpServerSelector:
    matchLabels:
      app.kubernetes.io/instance: homelab-pilot
  toolIndex:
    embeddingModelRef: nomic-embed   # the EmbeddingModel resource; its bound server supplies the endpoint
  metaTools:
    enabled: true
    maxResultsPerSearch: 10
```

The tool index is kept in the installation's vector store, in the gateway's namespace schema (KubemootConfig [`spec.vectorStore`](../kubemootconfig-guide/#vector-store)); the gateway names no store. `toolIndex.collection` is no longer read: the operator names the collection from the gateway's tool-index RAGSource.

`toolIndex.embeddingModelRef` names the `EmbeddingModel` resource the tool index embeds with (in the gateway's namespace, else the operator's namespace, never another tenant's). The operator takes the endpoint from that resource's `status.endpoint`, so the gateway names no server. Without it, `toolIndex.embeddingModel.model` names the resource, then the KubemootConfig default. The gateway's `ToolIndexEmbeddingResolved` condition is `False` and names the missing resource and the field that named it when no such `EmbeddingModel` exists. Changing the ref on a gateway whose tool index exists updates its RAGSource, which re-indexes the tool index once.

### Gateway with Credential Policies

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: MCPGateway
metadata:
  name: gateway-with-creds
spec:
  implementation: kubemoot
  credentialPolicies:
    - categories: ["kubernetes", "k8s"]
      serviceAccountName: mcp-k8s-access
    - categories: ["github"]
      secretRef: github-token
    - categories: ["*"]
      transport: stdio
```

## Related CRDs: MCPCatalog, MCPQualityPolicy, MCPServerReport

The MCPGateway works with three related CRDs for dynamic server discovery and quality filtering. These are used by the autonomic onboarding system (see [onboarding-guide.md](../operating/onboarding-guide.md)).

### MCPCatalog

MCPCatalog defines an external MCP server registry to discover servers from. The gateway references catalogs via `catalogRefs`.

**Short name:** `mcpcat`

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `type` | enum | (required) | `official-registry`, `smithery`, `glama`, `docker`, `npm`, `agent` |
| `url` | string | (required) | Catalog API endpoint or starting URL |
| `crewRef` | AskedCrewRef | | Crew the operator asks to discover servers (required for `type: agent`) |
| `queries` | []string | | Capabilities to search for (empty = all) |
| `syncInterval` | string | `24h` | Re-discovery interval |
| `maxServers` | int | 100 | Max servers to discover |
| `auth` | CatalogAuth | | Authentication for the catalog API |
| `qualityPolicyRef` | string | | MCPQualityPolicy to evaluate discovered servers |

For `type: agent` the operator asks the crew named in `crewRef` through its Moot's door, the way any other asker does, and the crew answers with the servers it found. See [Asking a crew](#asking-a-crew). A catalog that cannot be answered takes the reason as its phase (`Refused`, `Unreachable` or `NoAnswer`) and is retried on the next pass.

**Status** tracks `serversDiscovered`, `serversAllowed`, `serversBlocked`, and per-server details including quality decisions.

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: MCPCatalog
metadata:
  name: official-registry
spec:
  type: official-registry
  url: https://registry.modelcontextprotocol.io/v0/servers
  syncInterval: "24h"
  maxServers: 50
  qualityPolicyRef: quality-policy
```

**Warning:** Auto-syncing the official MCP registry can deploy community servers that crash. Keep MCPCatalog disabled until quality filtering is dependable enough to prevent broken deployments.

### MCPQualityPolicy

MCPQualityPolicy defines trust and quality filtering for discovered MCP servers. Evaluation order: allowing → blocking → tested → considering (AI evaluation).

**Short name:** `mqp`

#### Evaluation Pipeline

```
Discovered Server
    │
    ├── Allowing list match? ──── YES → Allow immediately
    │                              (essential infrastructure MCPs)
    ├── Blocking list match? ──── YES → Block immediately
    │                              (known bad, deprecated, suspicious)
    ├── Tested (MCPServerReport)? ── successRate > threshold → Allow
    │                              ── verdict: "avoid" → Block
    │
    └── Considering (AI eval) ──── crewRef: the crew judges the server
                                   ── confidence > threshold → decision
                                   ── below threshold → fallbackAction
```

| Field | Type | Description |
|-------|------|-------------|
| `allowing` | []AllowingEntry | Servers accepted without evaluation (name or author match) |
| `blocking` | []BlockingEntry | Servers rejected without evaluation (supports glob/regex, semver) |
| `tested` | TestedConfig | Use MCPServerReport trial history for decisions |
| `considering` | ConsideringConfig | AI-based evaluation for remaining servers |

#### ConsideringConfig

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `enabled` | bool | `true` | Enable AI evaluation |
| `crewRef` | AskedCrewRef | | Crew the operator asks to judge each server. Required while `enabled` is true |
| `criteria` | string | | Inline evaluation criteria |
| `criteriaFromConfigMap` | ConfigMapKeyRef | | Load criteria from ConfigMap |
| `confidenceThreshold` | string | `0.7` | Min confidence to accept AI decision |
| `timeoutSeconds` | int | 300 | Safety net for one question to the crew. The crew's answer ends a question, not the clock |
| `fallbackAction` | enum | `deny` | Action when the crew refuses, cannot be reached, gives no answer or is below the confidence threshold: `allow` or `deny` |

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: MCPQualityPolicy
metadata:
  name: quality-policy
spec:
  allowing:
    - author: "modelcontextprotocol"  # Official MCP servers
    - name: "mcp/kubernetes"          # Essential infrastructure
  blocking:
    - name:
        type: glob
        value: "*crypto*"
      reason: "Cryptocurrency-related servers not needed"
    - author:
        type: exact
        value: "known-bad-actor"
      reason: "Known malicious publisher"
  tested:
    enabled: true
    minSuccessRate: "0.8"
    blockBroken: true
  considering:
    enabled: true
    crewRef:
      name: homelab-pilot   # namespace defaults to the policy's
    confidenceThreshold: "0.7"
    fallbackAction: deny
```

#### Asking a crew

A policy and an agent catalog name a crew, never an agent. `crewRef` has a `name` and an optional `namespace` that defaults to the namespace of the object that holds it, and the namespace is the Moot whose door is asked. The operator asks `POST /api/v1/discussions/<crew>` on that Moot's `moot-door` Service as an ordinary asker, under its own identity: its ServiceAccount token, which the door verifies with a TokenReview and a SubjectAccessReview for `get` on the Crew. The operator's ClusterRole already holds `get` on Crews, and the operator needs no Secret access to ask. The conversation is incognito, so the crew writes nothing about the question to memory.

The operator follows the question by the door's own state: it reads the conversation's stream until the crew closes its thread, and opens it again while the conversation's state says a turn is still running, queued or paused. The `timeoutSeconds` safety net bounds a question that never ends and is not how a normal question ends.

The crew's own rule decides whether it answers. A door checks a Kubernetes token with its own check (`get` on the Crew), which a Moot's `askers` rule does not change, so the operator's ServiceAccount is admitted without an `askers` entry; the crew's installer admits it by granting `get` on the Crew, which the operator's ClusterRole already holds. A crew whose access rule refuses Kubernetes tokens, or a Moot that cannot be reached, leaves the question unanswered.

When the crew does not answer, the policy's `fallbackAction` applies and the policy's `EvaluatorReachable` condition says why:

| Reason | Status | Meaning |
|--------|--------|---------|
| `Answered` | True | The crew answered |
| `Refused` | False | The door or the crew's rule answered 401 or 403 |
| `Unreachable` | False | No door answered, or the door does not know the crew |
| `TokenUnreadable` | False | The operator's own ServiceAccount token could not be read, so no question was sent |
| `NoAnswer` | False | The crew accepted the question and ended it without an answer |

The condition is written when it changes, so a crew that stays down writes it once. Its message is one fixed sentence per reason; the detail of the failure (the status the door answered, the connection error) goes to the operator's log and to a Warning Event on the policy. The catalog controller is the one writer of the condition.

#### Discovery through a crew

`spec.metaTools.discovery` asks a crew the same way, but the gateway asks, not the operator. With `enabled: true` and a `crewRef`, the operator renders the address of the crew's Moot door and the crew's name into the gateway's configuration (and turns the meta-tools on, since discovery runs inside `search_tools`). When `search_tools` finds nothing, the gateway asks the crew through the door as its own ServiceAccount, and answers `searching`; the crew works on its own time and the search is retried. A door that refuses the gateway (401 or 403), cannot be reached or does not know the crew makes `search_tools` return `{"status": "unavailable", "reason": "Refused" | "Unreachable" | "NoAnswer" | "TokenUnreadable"}` at once; a crew that ends the question with no answer is reported the same way on the next empty search. The asked crew admits its askers: a crew ships a Role with `get` on exactly that Crew (by `resourceNames`) bound to the ServiceAccounts it admits, and the operator never grants it, so a gateway author who names a crew gains no access to it. The homelab-pilot crew chart does this for the operator (the quality policy) and for the gateway (discovery of itself), with `askers.operator` and `askers.gateway` as values (the gateway's own accounts by name, never the namespace's `default`). When the asked crew is someone else's, the one step is that crew's owner adding the gateway's ServiceAccount (the operator runs each gateway as its own ServiceAccount, named for the gateway, in the gateway's namespace, and as `<gateway>-credential-broker` when the gateway leases tokens; the operator grants those accounts nothing) to the crew's askers.

### MCPServerReport

MCPServerReport tracks deployment and runtime experience for an MCP server. One report per server accumulates trial records, enabling Kubemoot to learn which servers work reliably and which to avoid.

**Short name:** `mcprpt`

#### Verdicts

| Verdict | Meaning |
|---------|---------|
| `use` | Working reliably, recommended |
| `caution` | Flaky or mixed results |
| `avoid` | Broken, should not be deployed |
| `untested` | No trials recorded yet |

#### Trial Phases

Each trial records where in the lifecycle it succeeded or failed:

| Phase | Description |
|-------|-------------|
| `deploy` | Container started successfully |
| `connect` | Gateway connected to the server |
| `initialize` | MCP protocol handshake completed |
| `discover` | `tools/list` returned tools |
| `call` | A tool call executed successfully |

#### Spec (identity + admin curation)

| Field | Type | Description |
|-------|------|-------------|
| `serverName` | string | Canonical server name |
| `githubUrl` | string | Source repository URL |
| `registryType` | string | Package registry (npm, docker, pip) |
| `packageIdentifier` | string | Registry-specific package ID |
| `adminVerdict` | enum | Human-pinned verdict override: `use`, `caution`, `avoid` |
| `adminNotes` | string | Explanation for pinned verdict |
| `adminAuthor` | string | Who pinned the verdict |

#### Status (continuously updated)

| Field | Type | Description |
|-------|------|-------------|
| `verdict` | enum | Computed or admin-pinned verdict |
| `recommendedTransport` | string | Most reliable transport |
| `recommendedVersion` | string | Most recent successful version |
| `successCount` | int64 | Total successful trials |
| `failureCount` | int64 | Total failed trials |
| `successRate` | string | Computed ratio (0.0-1.0) |
| `trials` | []TrialRecord | Recent trial history (capped at 20) |
| `chroniclerNotes` | string | AI-generated analysis |

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: MCPServerReport
metadata:
  name: kafka-mcp-report
spec:
  serverName: kafka-mcp
  githubUrl: https://github.com/example/kafka-mcp
  registryType: docker
status:
  verdict: use
  recommendedTransport: stdio
  successRate: "0.95"
  successCount: 19
  failureCount: 1
```

Admin override example, with `kubectl kmoot` and with `kubectl` (`kubectl kmoot mcp report unpin kafka-mcp-report` removes it):
```bash
kubectl kmoot mcp report pin kafka-mcp-report --verdict avoid --notes "Crashes under load" --author ops-team

kubectl patch mcprpt kafka-mcp-report --type=merge -p \
  '{"spec":{"adminVerdict":"avoid","adminNotes":"Crashes under load","adminAuthor":"ops-team"}}'
```

## Troubleshooting

### 0 tools discovered

Check the full chain:
1. MCPServer pods are Running and Ready
2. MCPServer `status.endpoint` is set
3. MCPGateway's `mcpServerSelector` matches the server's labels
4. Gateway pod logs for initialization errors

### A server was down when the gateway first connected

The gateway does not cache a failed connection. The next call for that server connects again, so a tool server that starts slower than the gateway becomes usable without restarting the gateway. See [Reconnects and backoff](#reconnects-and-backoff) for what the call returns while the server is still down, and `GET /admin/servers` for the state and the reason of the last failure.

### Agent has no tools

Verify the agent's `KUBEMOOT_GATEWAY_ENDPOINT` env var points to the correct gateway service:
```bash
kubectl exec deploy/<agent-name> -- env | grep GATEWAY
```

### MCP bridge session ID missing

The bridge SSE endpoint event must include `sessionId=` in the data field. If the gateway logs show "skipping initialization" for a server, check the bridge version - older versions may not include the session ID.
