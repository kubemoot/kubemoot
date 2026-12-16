package ai.kubemoot.agent.gateway;

import com.fasterxml.jackson.databind.ObjectMapper;

import java.io.IOException;
import java.util.List;
import java.util.Map;

/**
 * What the gateway client needs from the tool gateway's proxy path: list the tools the agent may use
 * and call one, both with the agent's projected ServiceAccount token. The gateway package declares it
 * and the mcp package implements it, so the dependency runs one way, mcp to gateway.
 */
public interface ToolProxy {

    /** Reads the agent's current projected token; the kubelet renews the file in place. */
    @FunctionalInterface
    interface TokenSource {
        String read() throws IOException;
    }

    /** Makes the proxy for one gateway endpoint and token source. */
    @FunctionalInterface
    interface Factory {
        ToolProxy create(String endpoint, TokenSource token, ObjectMapper mapper);

        /** As {@link #create(String, TokenSource, ObjectMapper)}, also presenting the crew's token for calls between crews. */
        default ToolProxy create(String endpoint, TokenSource token, TokenSource crewToken, ObjectMapper mapper) {
            return create(endpoint, token, mapper);
        }
    }

    /** The tools the proxy lists for this agent. */
    List<GatewayClient.ToolInfo> list();

    /** Calls the tool; a refusal or a failure is the result's error, never an exception. */
    GatewayClient.ToolCallResult call(String server, String toolName, Map<String, Object> arguments,
                                      Map<String, Object> meta);
}
