package kubemoot.ai.mcpgateway.mcpserver;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import io.modelcontextprotocol.client.McpClient;
import io.modelcontextprotocol.client.McpSyncClient;
import io.modelcontextprotocol.client.transport.HttpClientSseClientTransport;
import io.modelcontextprotocol.client.transport.HttpClientStreamableHttpTransport;

import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.http.HttpRequest;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.Executors;

/**
 * What the tests of the gateway's MCP endpoint share: a backend MCP server that offers two tools,
 * and SDK clients that reach the endpoint over each of its transports as a given caller, whose
 * token the fake verifier of the tests reads as its account.
 */
public final class McpEndpointFixture {

    public static final String AGENT_ONE = "system:serviceaccount:crew-a:agent-one";
    public static final String AGENT_TWO = "system:serviceaccount:crew-a:agent-two";
    public static final String LIST = "{\"callers\":{\"" + AGENT_ONE + "\":[{\"server\":\"wx\",\"tool\":\"forecast\"}]}}";

    private McpEndpointFixture() {
    }

    /** A streamable-HTTP MCP server with the tools {@code forecast} and {@code radar}; it answers a call with the tool's name. */
    public static final class Backend {

        public final List<String> called = new CopyOnWriteArrayList<>();
        private final ObjectMapper mapper = new ObjectMapper();
        private final HttpServer http;

        public Backend() throws IOException {
            http = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
            http.createContext("/mcp", this::receive);
            http.setExecutor(Executors.newCachedThreadPool());
            http.start();
        }

        public String url() {
            return "http://127.0.0.1:" + http.getAddress().getPort();
        }

        public void stop() {
            http.stop(0);
        }

        private void receive(HttpExchange exchange) throws IOException {
            if (!"POST".equals(exchange.getRequestMethod())) {
                exchange.sendResponseHeaders("DELETE".equals(exchange.getRequestMethod()) ? 200 : 405, -1);
                exchange.close();
                return;
            }
            JsonNode request = mapper.readTree(exchange.getRequestBody());
            JsonNode id = request.get("id");
            if (id == null || id.isNull()) {
                exchange.sendResponseHeaders(202, -1);
                exchange.close();
                return;
            }
            String json = mapper.writeValueAsString(Map.of("jsonrpc", "2.0", "id", id, "result", resultFor(request)));
            byte[] body = json.getBytes(StandardCharsets.UTF_8);
            exchange.getResponseHeaders().add("Content-Type", "application/json");
            exchange.sendResponseHeaders(200, body.length);
            try (OutputStream out = exchange.getResponseBody()) {
                out.write(body);
            }
        }

        private Object resultFor(JsonNode request) {
            return switch (request.path("method").asText()) {
                case "initialize" -> Map.of("protocolVersion", "2025-06-18",
                    "capabilities", Map.of("tools", Map.of()), "serverInfo", Map.of("name", "wx", "version", "1"));
                case "tools/list" -> Map.of("tools", List.of(tool("forecast"), tool("radar")));
                default -> answer(request.path("params").path("name").asText());
            };
        }

        private static Map<String, Object> tool(String name) {
            return Map.of("name", name, "description", name, "inputSchema", Map.of("type", "object"));
        }

        private Object answer(String tool) {
            called.add(tool);
            return Map.of("content", List.of(Map.of("type", "text", "text", "wx:" + tool)));
        }
    }

    /** An SDK client of the endpoint over Streamable HTTP, as the caller {@code subject} (none when null). */
    public static McpSyncClient streamable(int port, String subject) {
        var transport = HttpClientStreamableHttpTransport.builder("http://127.0.0.1:" + port)
            .endpoint("/mcp").requestBuilder(requestAs(subject)).build();
        return McpClient.sync(transport).requestTimeout(Duration.ofSeconds(10)).build();
    }

    /** An SDK client of the endpoint over SSE, as the caller {@code subject} (none when null). */
    public static McpSyncClient sse(int port, String subject) {
        var transport = HttpClientSseClientTransport.builder("http://127.0.0.1:" + port)
            .sseEndpoint("/mcp").requestBuilder(requestAs(subject)).build();
        return McpClient.sync(transport).requestTimeout(Duration.ofSeconds(10)).build();
    }

    /** As {@link #streamable(int, String)}, also presenting a crew's token on every request. */
    public static McpSyncClient streamable(int port, String subject, String crewToken) {
        var transport = HttpClientStreamableHttpTransport.builder("http://127.0.0.1:" + port)
            .endpoint("/mcp").requestBuilder(requestAs(subject).header("X-Kubemoot-Crew-Token", crewToken)).build();
        return McpClient.sync(transport).requestTimeout(Duration.ofSeconds(10)).build();
    }

    /** As {@link #sse(int, String)}, also presenting a crew's token on every request. */
    public static McpSyncClient sse(int port, String subject, String crewToken) {
        var transport = HttpClientSseClientTransport.builder("http://127.0.0.1:" + port)
            .sseEndpoint("/mcp").requestBuilder(requestAs(subject).header("X-Kubemoot-Crew-Token", crewToken)).build();
        return McpClient.sync(transport).requestTimeout(Duration.ofSeconds(10)).build();
    }

    public static HttpRequest.Builder requestAs(String subject) {
        HttpRequest.Builder builder = HttpRequest.newBuilder();
        if (subject != null) {
            builder.header("Authorization", "Bearer " + subject);
        }
        return builder;
    }
}
