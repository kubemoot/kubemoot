# mcp-gateway

The Kubemoot MCP gateway: one endpoint for the agents of a namespace that routes each tool call to the MCP server it belongs to. A Spring Boot service (JVM image); the operator deploys it from an `MCPGateway` resource and registers the `MCPServer` resources it fronts.

## MCP through the official SDK

The gateway speaks MCP only through the official [MCP Java SDK](https://github.com/modelcontextprotocol/java-sdk):

- toward each backend server it is an SDK client, one session per server (Streamable HTTP, or SSE for a stdio server behind the mcp-bridge);
- toward agents it is an SDK server at `/mcp`, offering Streamable HTTP and, while a client still uses it, SSE (`GET /mcp`, `POST /mcp/messages`).

No class here builds or parses JSON-RPC messages or holds its own MCP transport; the architecture rule `mcp-gateway-uses-the-sdk` checks that in CI. The SDK is pinned to one exact version in `build.gradle.kts` and updated by Renovate. Its Spring transports come from Spring AI's `mcp-spring-webflux` and `mcp-spring-webmvc`, which build on the SDK's `mcp-core`.

What stays Kubemoot's, on the SDK's hooks: the caller header and the session bound to its opener (`mcpserver/SessionGuard`), per-person credentials and tool lists, argument rules, the result size limit, description overrides, tool search and the name prefixes for tools two servers share.

Settings, the admin API and the failure behavior are in [the MCPGateway guide](../docs/reference/mcpgateway-guide.md).

## Build and test

```
./gradlew test      # unit and Spring tests
./gradlew check     # adds checkstyle
```
