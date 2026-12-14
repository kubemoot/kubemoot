package ai.kubemoot.agent.mcp;

import ai.kubemoot.agent.gateway.ToolProxy;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Tag;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertInstanceOf;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertThrows;

@Tag("short")
class ProxyToolsFactoryTest {

    @Test
    void makesTheMcpBackedProxy() {
        ToolProxy proxy = new ProxyToolsFactory().create("http://127.0.0.1:1/mcp", () -> "t", new ObjectMapper());
        assertNotNull(proxy);
        assertInstanceOf(McpClientService.ProxyTools.class, proxy);
    }

    @Test
    void anUnparseableEndpointIsRefused() {
        var factory = new ProxyToolsFactory();
        var mapper = new ObjectMapper();
        assertThrows(IllegalArgumentException.class, () -> factory.create("not a uri", () -> "t", mapper));
    }
}
