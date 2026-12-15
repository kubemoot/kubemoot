package kubemoot.ai.mcpgateway.service;

import java.util.Map;

/** A fake server answers by hand. */
class FakeServerTest {

    Map<String, Object> reply(Object id) {
        return Map.of("jsonrpc", "2.0", "id", id, "method", "tools/call");
    }
}
