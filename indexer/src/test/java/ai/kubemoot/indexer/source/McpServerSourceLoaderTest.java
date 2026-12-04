package ai.kubemoot.indexer.source;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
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

    private McpToolLister limited(int pages, int tools, java.time.Duration time) {
        return new McpToolLister(pages, tools, time);
    }

    @Test
    void aServerThatNeverEndsItsListingFailsTheBuildAtThePageCap() throws IOException {
        try (McpStubServer server = new McpStubServer(TOOLS, 1, McpStubServer.Paging.ENDLESS, null, null)) {
            IllegalStateException e = assertThrows(IllegalStateException.class,
                () -> limited(5, 1000, java.time.Duration.ofMinutes(1)).list(server.url(), McpToolLister.STREAMABLE_HTTP));

            assertTrue(e.getMessage().contains("more than 5 pages"), e.getMessage());
            assertTrue(e.getMessage().contains("nothing is indexed"), e.getMessage());
            assertEquals(5, server.listCalls.get());
        }
    }

    @Test
    void aServerThatRepeatsACursorFailsTheBuildAtOnce() throws IOException {
        try (McpStubServer server = new McpStubServer(TOOLS, 1, McpStubServer.Paging.REPEATED, null, null)) {
            IllegalStateException e = assertThrows(IllegalStateException.class,
                () -> limited(50, 1000, java.time.Duration.ofMinutes(1)).list(server.url(), McpToolLister.STREAMABLE_HTTP));

            assertTrue(e.getMessage().contains("'same' twice"), e.getMessage());
            assertEquals(2, server.listCalls.get(), "the repeated cursor is seen on the second page, not at the cap");
        }
    }

    @Test
    void moreToolsThanTheCapFailTheBuild() throws IOException {
        try (McpStubServer server = new McpStubServer(List.of("a", "b", "c", "d"), 10)) {
            IllegalStateException e = assertThrows(IllegalStateException.class,
                () -> limited(50, 3, java.time.Duration.ofMinutes(1)).list(server.url(), McpToolLister.STREAMABLE_HTTP));

            assertTrue(e.getMessage().contains("more than 3 tools"), e.getMessage());
        }
    }

    @Test
    void aListingThatTakesTooLongFailsTheBuild() throws IOException {
        try (McpStubServer server = new McpStubServer(TOOLS, 1)) {
            IllegalStateException e = assertThrows(IllegalStateException.class,
                () -> limited(50, 1000, java.time.Duration.ZERO).list(server.url(), McpToolLister.STREAMABLE_HTTP));

            assertTrue(e.getMessage().contains("longer than"), e.getMessage());
        }
    }

    @Test
    void theToolsAreSortedByNameAndListedOncePerRun() throws IOException {
        try (McpStubServer server = new McpStubServer(List.of("zeta", "alpha", "mid"), 10)) {
            McpToolLister lister = new McpToolLister();
            List<String> first = lister.list(server.url(), McpToolLister.STREAMABLE_HTTP).stream().map(McpToolLister.Tool::name).toList();
            List<String> second = lister.list(server.url(), McpToolLister.STREAMABLE_HTTP).stream().map(McpToolLister.Tool::name).toList();

            assertEquals(List.of("alpha", "mid", "zeta"), first);
            assertEquals(first, second);
            assertEquals(1, server.listCalls.get(), "the checksum and the index read one listing");
        }
    }

    @Test
    void aBearerTokenAuthenticatesTheListing() throws IOException {
        try (McpStubServer server = new McpStubServer(TOOLS, 10, McpStubServer.Paging.NORMAL, "Authorization", "Bearer s3cret")) {
            McpToolLister lister = new McpToolLister();

            assertThrows(IllegalStateException.class, () -> lister.list(server.url(), McpToolLister.STREAMABLE_HTTP));
            assertEquals(3, new McpToolLister().list(server.url(), McpToolLister.STREAMABLE_HTTP,
                new McpToolLister.Auth("s3cret", null, null)).size());
            assertEquals(3, new McpToolLister().list(server.url(), McpToolLister.SSE,
                new McpToolLister.Auth("s3cret", null, null)).size());
        }
    }

    @Test
    void anApiKeyGoesInTheNamedHeaderAndABearerTokenWins() throws IOException {
        try (McpStubServer server = new McpStubServer(TOOLS, 10, McpStubServer.Paging.NORMAL, "X-Tool-Key", "k-1")) {
            assertEquals(3, new McpToolLister().list(server.url(), McpToolLister.STREAMABLE_HTTP,
                new McpToolLister.Auth(null, "k-1", "X-Tool-Key")).size());
        }
        try (McpStubServer server = new McpStubServer(TOOLS, 10, McpStubServer.Paging.NORMAL, "Authorization", "Bearer b")) {
            assertEquals(3, new McpToolLister().list(server.url(), McpToolLister.STREAMABLE_HTTP,
                new McpToolLister.Auth("b", "ignored", "X-Other")).size());
        }
    }

    @Test
    void credentialsInTheUrlAreRedactedFromTheFailure() {
        IllegalStateException e = assertThrows(IllegalStateException.class,
            () -> new McpToolLister().list("http://user:p4ss@127.0.0.1:1", McpToolLister.STREAMABLE_HTTP));

        assertFalse(e.getMessage().contains("p4ss"), e.getMessage());
        assertTrue(e.getMessage().contains("***@"), e.getMessage());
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
