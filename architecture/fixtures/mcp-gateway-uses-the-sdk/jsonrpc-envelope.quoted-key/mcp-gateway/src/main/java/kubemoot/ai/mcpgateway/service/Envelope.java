package kubemoot.ai.mcpgateway.service;

import java.util.Map;

/** Builds a message by hand. */
class Envelope {

    Map<String, Object> message(Object id) {
        return Map.of("jsonrpc", "2.0", "id", id);
    }
}
