---
title: "MCP Tools"
weight: 50
description: "How agents gain capabilities through MCP servers and the gateway."
---

An agent's knowledge comes from its model and its RAG sources; its *abilities* - to
read a cluster, query a database, search the web - come from **tools**. Kubemoot
exposes tools through the [Model Context Protocol (MCP)](https://modelcontextprotocol.io),
so any MCP server becomes a capability a crew can use.

## Servers, gateway, agents

Three resources form the tool chain, and agents never connect to a tool server
directly:

```
Agent → MCPGateway → MCPServer
```

- An **MCPServer** deploys one MCP tool server (a container image) and manages its
  lifecycle: the deployment, health probes, and - for the many servers that only
  speak stdio - an auto-injected `mcp-bridge` sidecar that bridges HTTP/SSE to the
  server's stdin/stdout.
- An **MCPGateway** is the hub agents talk to. It discovers MCPServers by label
  selector, performs the MCP handshake with each, aggregates all their tools, and
  routes an agent's tool call to the right server.
- An **Agent** reaches the gateway through its runtime and sees the union of tools the
  gateway exposes, narrowed by the agent's own `enabledTools` / `disabledTools`.

This indirection means you can add or remove a tool server, or scale the gateway,
without touching agent specs - the gateway rediscovers servers and re-aggregates tools.

## How tools are scoped to their server

A tool belongs to the MCPServer that offers it. The gateway keys every tool by the pair of
server and name, and routes a call only to the server the tool came from. It never picks a
server by the tool name alone, so two servers that offer the same name do not share calls.
This matters most when one server holds a shared key and another holds each person's own
access: a call meant for the person's server cannot reach the shared one.

What an agent writes in `spec.enabledTools` decides which tool it means:

- **`search`**, a bare name, works as it always has while exactly one server offers it.
- **`oreilly-person-mcp/search`**, a server and a name, means that server's tool and no other.
  Write it this way when two servers offer the same name.
- When a bare name is offered by two or more servers, the agent is not given it and nothing is
  called. The Agent's `ToolsResolved` condition says which servers offer the tool, and the
  agent's failure signal says the same when it is asked to work. Name a server to fix it. The
  operator never guesses one. The condition counts only the tools of MCPServers that are ready.

What the model sees stays the plain name. The name changes only when two tools one agent can
use share a name (an agent that lists no `enabledTools` and so receives every tool, or one that
names both servers' tools): each of those is given as `<server>__<tool>`, for example
`oreilly-mcp__search` and `oreilly-person-mcp__search`. The prefix is only the server's name,
so it is the same on every turn. Before the call leaves the agent, the runtime removes the
prefix and sends the server and the tool's own name to the gateway. An agent whose tools do
not collide sees exactly the names it saw before, so crews and prompts do not change.

A name in `disabledTools` turns off that tool on every server; `server/tool` turns off one
server's tool.

The gateway applies the same rule to its own MCP endpoint (`tools/list` and `tools/call`): a
client sees `server__tool` only for a name two servers share, and a bare name two servers offer
is refused with an error that lists them. `POST /tools/{name}/call` takes an optional `server`
(the MCPServer's name) next to `arguments`; without it the tool must have one owner. The
operator records the tool names each registered MCPServer offers in its `status.tools`.

The model is told each parameter's schema as the tool server declares it (type, allowed
values, nested fields and defaults), so it can send a number as a number and a list as a
list. A reference to a shared definition is replaced by the
definition itself, up to 64 per parameter; one that leads back to itself allows any value.

## Keep an agent's tool set small

Tool-calling reliability falls off as the tool count grows. A capable model handles
roughly 10-15 tools well; beyond that, selection degrades. So tools are scoped per
agent rather than handed wholesale to every agent: a Tooler gets the handful that
fit its domain, set with `spec.enabledTools`. When a useful server carries far more
tools than one agent should hold, split it across more than one Tooler.

## Where tools come from

You declare MCPServers directly. When no existing agent can answer a question, the
coordinator signals a capability gap, and an agent running in onboarding mode can
propose an MCP server and, on user consent, reply with a proposed `MCPServer` manifest.
Applying it and wiring the new server to a Tooler agent are manual steps today. See
[Onboard MCP Tools](../../user-guides/onboard-mcp-tools/) for the workflow and the
[MCPServer](../../reference/mcpserver-guide/) and
[MCPGateway](../../reference/mcpgateway-guide/) references for the specs. Discovering servers
from public and private registries is on the
[Roadmap](../../introduction/roadmap/#mcp-sources-from-public-and-private-registries).

For how tool definitions and results fit among the other parts of an agent's context, see
[Agent Context](../agent-context/#tool-and-environment-output).
