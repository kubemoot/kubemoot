package kubemoot;

import java.util.Map;

/** The agent runtime's own use of the protocol. */
class Own {

    Map<String, Object> message(Object id) {
        return Map.of("jsonrpc", "2.0", "id", id, "method", "tools/call");
    }
}
