package ai.kubemoot.indexer.testsupport;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ArrayNode;
import com.fasterxml.jackson.databind.node.ObjectNode;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.concurrent.Executors;
import java.util.concurrent.atomic.AtomicReference;

/**
 * An MCP server for tests, in the two shapes a Kubemoot tool server has: streamable HTTP at /mcp (JSON
 * answers, stateless) and the stdio bridge's SSE at /sse with POSTs to /message. It answers
 * initialize and tools/list (in pages of {@code pageSize}) and refuses everything else, and anything
 * outside those paths answers 404 the way a tool server answers a registry's GET /servers.
 */
public final class McpStubServer implements AutoCloseable {

    private static final ObjectMapper MAPPER = new ObjectMapper();

    private final HttpServer server;
    private final AtomicReference<OutputStream> sse = new AtomicReference<>();
    private final List<String> toolNames;
    private final int pageSize;
    private final Paging paging;
    private final String requiredHeader;
    private final String requiredValue;
    /** How many tools/list requests the server has answered. */
    public final java.util.concurrent.atomic.AtomicInteger listCalls = new java.util.concurrent.atomic.AtomicInteger();

    /** How the server pages its listing. */
    public enum Paging {
        /** Pages of pageSize tools, then no cursor. */
        NORMAL,
        /** A new cursor with every page, forever. */
        ENDLESS,
        /** The same cursor with every page, forever. */
        REPEATED
    }

    public McpStubServer(List<String> toolNames, int pageSize) throws IOException {
        this(toolNames, pageSize, Paging.NORMAL, null, null);
    }

    /** A server that asks for {@code header: value} on every request and answers 401 without it. */
    public McpStubServer(List<String> toolNames, int pageSize, Paging paging, String requiredHeader, String requiredValue)
        throws IOException {
        this.toolNames = toolNames;
        this.pageSize = pageSize;
        this.paging = paging;
        this.requiredHeader = requiredHeader;
        this.requiredValue = requiredValue;
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.setExecutor(Executors.newCachedThreadPool());
        server.createContext("/mcp", this::streamable);
        server.createContext("/sse", this::openSse);
        server.createContext("/message", this::message);
        server.start();
    }

    public String url() {
        return "http://127.0.0.1:" + server.getAddress().getPort();
    }

    @Override
    public void close() {
        server.stop(0);
    }

    private void streamable(HttpExchange exchange) throws IOException {
        try (exchange) {
            if (unauthorized(exchange)) {
                exchange.sendResponseHeaders(401, -1);
                return;
            }
            if (!"POST".equals(exchange.getRequestMethod())) {
                exchange.sendResponseHeaders(405, -1);
                return;
            }
            JsonNode request = MAPPER.readTree(exchange.getRequestBody().readAllBytes());
            if (!request.has("id")) {
                exchange.sendResponseHeaders(202, -1);
                return;
            }
            byte[] body = MAPPER.writeValueAsBytes(answer(request));
            exchange.getResponseHeaders().add("Content-Type", "application/json");
            exchange.sendResponseHeaders(200, body.length);
            exchange.getResponseBody().write(body);
        }
    }

    private boolean unauthorized(HttpExchange exchange) {
        return requiredHeader != null && !requiredValue.equals(exchange.getRequestHeaders().getFirst(requiredHeader));
    }

    private void openSse(HttpExchange exchange) throws IOException {
        if (unauthorized(exchange)) {
            exchange.sendResponseHeaders(401, -1);
            exchange.close();
            return;
        }
        exchange.getResponseHeaders().add("Content-Type", "text/event-stream");
        exchange.sendResponseHeaders(200, 0);
        OutputStream out = exchange.getResponseBody();
        sse.set(out);
        out.write("event: endpoint\ndata: /message?sessionId=s1\n\n".getBytes(StandardCharsets.UTF_8));
        out.flush();
    }

    private void message(HttpExchange exchange) throws IOException {
        try (exchange) {
            JsonNode request = MAPPER.readTree(exchange.getRequestBody().readAllBytes());
            exchange.sendResponseHeaders(202, -1);
            if (request.has("id")) {
                String event = "event: message\ndata: " + MAPPER.writeValueAsString(answer(request)) + "\n\n";
                OutputStream out = sse.get();
                synchronized (this) {
                    out.write(event.getBytes(StandardCharsets.UTF_8));
                    out.flush();
                }
            }
        }
    }

    private ObjectNode answer(JsonNode request) {
        ObjectNode response = MAPPER.createObjectNode().put("jsonrpc", "2.0");
        response.set("id", request.get("id"));
        switch (request.path("method").asText()) {
            case "initialize" -> response.set("result", MAPPER.createObjectNode()
                .put("protocolVersion", request.path("params").path("protocolVersion").asText())
                .<ObjectNode>set("capabilities", MAPPER.createObjectNode().set("tools", MAPPER.createObjectNode()))
                .<ObjectNode>set("serverInfo", MAPPER.createObjectNode().put("name", "stub").put("version", "1")));
            case "tools/list" -> response.set("result", page(request.path("params").path("cursor").asText("")));
            default -> response.set("error", MAPPER.createObjectNode().put("code", -32601).put("message", "no such method"));
        }
        return response;
    }

    private ObjectNode page(String cursor) {
        listCalls.incrementAndGet();
        if (paging != Paging.NORMAL) {
            return endlessPage(cursor);
        }
        int from = cursor.isEmpty() ? 0 : Integer.parseInt(cursor);
        int to = Math.min(toolNames.size(), from + pageSize);
        ArrayNode tools = MAPPER.createArrayNode();
        for (String name : toolNames.subList(from, to)) {
            tools.add(MAPPER.createObjectNode().put("name", name).put("description", "Does " + name)
                .<ObjectNode>set("inputSchema", MAPPER.createObjectNode().put("type", "object")
                    .set("properties", MAPPER.createObjectNode().set("q", MAPPER.createObjectNode().put("type", "string")))));
        }
        ObjectNode result = MAPPER.createObjectNode();
        result.set("tools", tools);
        if (to < toolNames.size()) {
            result.put("nextCursor", String.valueOf(to));
        }
        return result;
    }

    /** A page of one tool whose cursor never ends the listing. */
    private ObjectNode endlessPage(String cursor) {
        int n = cursor.isEmpty() ? 0 : cursor.hashCode() & 0xffff;
        ArrayNode tools = MAPPER.createArrayNode();
        tools.add(MAPPER.createObjectNode().put("name", "tool_" + listCalls.get() + "_" + n).put("description", "d")
            .<ObjectNode>set("inputSchema", MAPPER.createObjectNode().put("type", "object")));
        ObjectNode result = MAPPER.createObjectNode();
        result.set("tools", tools);
        result.put("nextCursor", paging == Paging.REPEATED ? "same" : "c" + listCalls.get());
        return result;
    }
}
