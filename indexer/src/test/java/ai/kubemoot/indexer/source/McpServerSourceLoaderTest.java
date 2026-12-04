package ai.kubemoot.indexer.source;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

import ai.kubemoot.indexer.config.IndexerConfig;
import ai.kubemoot.indexer.testsupport.McpStubServer;
import java.io.IOException;
import java.util.List;
import org.junit.jupiter.api.Tag;
import org.junit.jupiter.api.Test;
import org.springframework.ai.document.Document;

/**
 * The mcp-server source asks the server for its tools with tools/list, over both transports a Kubemoot
 * tool server has, and never calls a registry API on it.
 */
@Tag("medium")
class McpServerSourceLoaderTest {

    private static final List<String> TOOLS = List.of("fetch", "fetch_html", "robots");

    private McpServerSourceLoader loader(String url, String transport, String name) {
        IndexerConfig config = mock(IndexerConfig.class);
        when(config.mcpServerUrl()).thenReturn(url);
        when(config.mcpServerTransport()).thenReturn(transport);
        when(config.mcpServerName()).thenReturn(name);
        return new McpServerSourceLoader(config, new McpToolLister());
    }

    @Test
    void listsTheToolsOfAStreamableHttpServerAcrossPages() throws IOException {
        try (McpStubServer server = new McpStubServer(TOOLS, 2)) {
            List<Document> docs = loader(server.url(), McpToolLister.STREAMABLE_HTTP, "fetch-mcp").load();

            assertEquals(3, docs.size());
            assertEquals("fetch-mcp:fetch_html", docs.get(1).getMetadata().get("full_tool_name"));
            assertEquals("mcp-server", docs.get(0).getMetadata().get("source"));
            assertEquals(server.url(), docs.get(0).getMetadata().get("server_url"));
            assertTrue(docs.get(0).getText().contains("Tool: fetch"), docs.get(0).getText());
            assertTrue(docs.get(0).getText().contains("Does fetch"));
            assertTrue(String.valueOf(docs.get(0).getMetadata().get("parameters")).contains("\"q\""));
        }
    }

    @Test
    void listsTheToolsOfAStdioBridgeOverSse() throws IOException {
        try (McpStubServer server = new McpStubServer(TOOLS, 10)) {
            List<Document> docs = loader(server.url(), McpToolLister.SSE, "nats-mcp").load();

            assertEquals(List.of("nats-mcp:fetch", "nats-mcp:fetch_html", "nats-mcp:robots"),
                docs.stream().map(d -> (String) d.getMetadata().get("full_tool_name")).toList());
        }
    }

    @Test
    void theServerNameDefaultsToTheHostOfItsAddress() throws IOException {
        try (McpStubServer server = new McpStubServer(TOOLS, 10)) {
            List<Document> docs = loader(server.url(), McpToolLister.STREAMABLE_HTTP, null).load();

            assertEquals("127.0.0.1", docs.get(0).getMetadata().get("server_name"));
        }
    }

    @Test
    void aServerThatIsNotAnMcpServerIsAFailureNotAnEmptyIndex() throws IOException {
        // A plain HTTP server: it answers 404 to everything, as a tool server does to GET /servers.
        com.sun.net.httpserver.HttpServer plain = com.sun.net.httpserver.HttpServer.create(new java.net.InetSocketAddress("127.0.0.1", 0), 0);
        plain.start();
        try {
            String url = "http://127.0.0.1:" + plain.getAddress().getPort();
            IllegalStateException e = assertThrows(IllegalStateException.class,
                () -> loader(url, McpToolLister.STREAMABLE_HTTP, "x").load());
            assertTrue(e.getMessage().contains("Failed to list the tools"), e.getMessage());
        } finally {
            plain.stop(0);
        }
    }

    @Test
    void anUnknownTransportIsRefused() {
        assertThrows(IllegalArgumentException.class, () -> loader("http://127.0.0.1:1", "carrier-pigeon", "x").load());
    }

    @Test
    void theUrlIsRequired() {
        assertThrows(IllegalArgumentException.class, () -> loader("", McpToolLister.STREAMABLE_HTTP, "x").load());
    }

    @Test
    void supportsOnlyItsOwnSourceType() {
        McpServerSourceLoader loader = loader("http://x", "sse", "x");
        assertTrue(loader.supports("mcp-server"));
        assertTrue(loader.supports("MCP-Server"));
        assertEquals(false, loader.supports("mcp-registry"));
    }
}
