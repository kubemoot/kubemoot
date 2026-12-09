package ai.kubemoot.agent.rag;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
import com.sun.net.httpserver.HttpServer;

import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;

/**
 * A retrieval engine stand-in: an MCP server at /mcp or at the path the test names (streamable HTTP, JSON
 * answers, stateless) with one search tool, as the query services serve it. It records the arguments of each tool call, and answers
 * the call with what the test set.
 */
final class McpStubServer implements AutoCloseable {

    static final String PASSAGES =
            "{\"passages\":[{\"text\":\"Degraded means the coordinator cannot be scheduled.\",\"source\":\"docs/status.md\","
                    + "\"score\":0.6,\"metadata\":{\"file_path\":\"docs/status.md\"}}]}";

    private static final ObjectMapper MAPPER = new ObjectMapper();

    private final HttpServer server;
    private final String tool;
    /** The arguments of every tools/call, in order. */
    final List<JsonNode> calls = Collections.synchronizedList(new ArrayList<>());
    /** The structured answer of tools/call, as JSON text; null answers with text only. */
    volatile String structured = PASSAGES;
    volatile boolean toolError = false;
    /** When set, every request is refused with this HTTP status. */
    volatile int httpStatus = 0;
    /** The tool names the stub lists. */
    volatile List<String> tools;

    McpStubServer(String tool) throws IOException {
        this(tool, "/mcp");
    }

    /** A stub that serves MCP only at {@code path}, as a query service serving several sources does. */
    McpStubServer(String tool, String path) throws IOException {
        this.tool = tool;
        this.tools = List.of(tool);
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext(path, exchange -> {
            try (exchange) {
                boolean upgrade = exchange.getRequestHeaders().containsKey("Upgrade");
                if (upgrade || httpStatus != 0) {
                    reply(exchange, upgrade ? 422 : httpStatus, "{\"detail\":\"refused\"}");
                    return;
                }
                JsonNode request = MAPPER.readTree(exchange.getRequestBody().readAllBytes());
                if (!request.has("id")) {
                    exchange.sendResponseHeaders(202, -1);
                    return;
                }
                reply(exchange, 200, MAPPER.writeValueAsString(answer(request)));
            }
        });
        server.start();
    }

    private ObjectNode answer(JsonNode request) {
        ObjectNode response = MAPPER.createObjectNode().put("jsonrpc", "2.0");
        response.set("id", request.get("id"));
        switch (request.path("method").asText()) {
            case "initialize" -> response.set("result", MAPPER.createObjectNode()
                    .put("protocolVersion", request.path("params").path("protocolVersion").asText())
                    .<ObjectNode>set("capabilities", MAPPER.createObjectNode().set("tools", MAPPER.createObjectNode()))
                    .<ObjectNode>set("serverInfo", MAPPER.createObjectNode().put("name", "stub").put("version", "1")));
            case "tools/list" -> response.set("result", MAPPER.createObjectNode().set("tools", toolList()));
            case "tools/call" -> response.set("result", callResult(request.path("params")));
            default -> response.set("error", MAPPER.createObjectNode().put("code", -32601).put("message", "no such method"));
        }
        return response;
    }

    private com.fasterxml.jackson.databind.node.ArrayNode toolList() {
        var array = MAPPER.createArrayNode();
        for (String name : tools) {
            array.add(MAPPER.createObjectNode().put("name", name).put("description", "search")
                    .<ObjectNode>set("inputSchema", MAPPER.createObjectNode().put("type", "object")));
        }
        return array;
    }

    private ObjectNode callResult(JsonNode params) {
        calls.add(params.path("arguments"));
        ObjectNode result = MAPPER.createObjectNode();
        result.set("content", MAPPER.createArrayNode().add(MAPPER.createObjectNode().put("type", "text").put("text", "text answer")));
        if (toolError) {
            return result.put("isError", true);
        }
        if (structured != null) {
            try {
                result.set("structuredContent", MAPPER.readTree(structured));
            } catch (IOException e) {
                throw new IllegalStateException(e);
            }
        }
        return result;
    }

    private static void reply(com.sun.net.httpserver.HttpExchange exchange, int status, String body) throws IOException {
        byte[] bytes = body.getBytes(StandardCharsets.UTF_8);
        exchange.getResponseHeaders().add("Content-Type", "application/json");
        exchange.sendResponseHeaders(status, bytes.length);
        exchange.getResponseBody().write(bytes);
    }

    /** The base address, which the runtime reaches the MCP endpoint from by adding /mcp. */
    String endpoint() {
        return "http://127.0.0.1:" + server.getAddress().getPort();
    }

    String toolName() {
        return tool;
    }

    @Override
    public void close() {
        server.stop(0);
    }
}
