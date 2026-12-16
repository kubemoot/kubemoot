package ai.kubemoot.agent.mcp;

import ai.kubemoot.agent.gateway.ToolProxy;
import com.fasterxml.jackson.databind.ObjectMapper;
import jakarta.enterprise.context.ApplicationScoped;

/** Makes the MCP-backed {@link ToolProxy} the gateway client injects; the gateway package never names this package. */
@ApplicationScoped
public class ProxyToolsFactory implements ToolProxy.Factory {

    @Override
    public ToolProxy create(String endpoint, ToolProxy.TokenSource token, ObjectMapper mapper) {
        return new McpClientService.ProxyTools(endpoint, token, mapper);
    }

    @Override
    public ToolProxy create(String endpoint, ToolProxy.TokenSource token, ToolProxy.TokenSource crewToken,
                            ObjectMapper mapper) {
        return new McpClientService.ProxyTools(endpoint, token, crewToken, mapper);
    }
}
