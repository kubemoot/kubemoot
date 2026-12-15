package kubemoot.ai.mcpgateway.service;

import com.sun.net.httpserver.HttpExchange;

import java.io.IOException;

/**
 * What every fake streamable-HTTP MCP backend of these tests does for a request that is not a POST.
 * The MCP SDK client opens an event stream with a GET after the handshake and ends its session with a
 * DELETE; a server that offers no stream answers the GET 405, as the specification says, and
 * accepts the DELETE.
 */
final class FakeMcp {

    private FakeMcp() {
    }

    /** Answers a GET or DELETE as a server without a standalone stream does; true when it did. */
    static boolean answeredNonPost(HttpExchange exchange) throws IOException {
        String method = exchange.getRequestMethod();
        if ("POST".equals(method)) {
            return false;
        }
        exchange.sendResponseHeaders("DELETE".equals(method) ? 200 : 405, -1);
        exchange.close();
        return true;
    }
}
