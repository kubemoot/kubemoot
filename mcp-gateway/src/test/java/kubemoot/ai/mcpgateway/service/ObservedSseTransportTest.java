package kubemoot.ai.mcpgateway.service;

import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import io.modelcontextprotocol.json.McpJsonDefaults;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.ai.mcp.client.webflux.transport.WebFluxSseClientTransport;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.core.Disposable;
import reactor.core.publisher.Flux;

import java.io.IOException;
import java.io.OutputStream;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * The SSE client transport the gateway wraps overrides a protected hook of a Spring AI class that is
 * deprecated for removal. These tests fail loudly, naming the hook, when a Spring AI bump changes
 * it, and show the wrapper tells the gateway when the stream ends.
 */
@SuppressWarnings("removal") // the class under test wraps a Spring AI class deprecated for removal
class ObservedSseTransportTest {

    private static final String HOOK = "eventStream";
    private static final String SSE_PATH = "/sse";
    private static final long DEADLINE_SECONDS = 15;

    private final AtomicInteger ends = new AtomicInteger();
    private final AtomicReference<Throwable> failure = new AtomicReference<>();
    private final CountDownLatch ended = new CountDownLatch(1);
    private HttpServer backend;
    private Disposable connection;

    @BeforeEach
    void start() throws IOException {
        backend = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        backend.createContext(SSE_PATH, this::announceAndClose);
        backend.setExecutor(Executors.newCachedThreadPool());
        backend.start();
    }

    @AfterEach
    void stop() {
        if (connection != null) {
            connection.dispose();
        }
        backend.stop(0);
    }

    /** A bridge that announces its message endpoint and then goes away, ending the stream. */
    private void announceAndClose(HttpExchange exchange) throws IOException {
        exchange.getResponseHeaders().add("Content-Type", "text/event-stream");
        exchange.sendResponseHeaders(200, 0);
        try (OutputStream out = exchange.getResponseBody()) {
            out.write("event: endpoint\ndata: /message?sessionId=s-1\n\n".getBytes(StandardCharsets.UTF_8));
            out.flush();
        }
    }

    @Test
    void theHookTheWrapperOverridesStillExistsWithTheShapeItRelaysOn() throws NoSuchMethodException {
        Method hook = WebFluxSseClientTransport.class.getDeclaredMethod(HOOK);

        assertTrue(Modifier.isProtected(hook.getModifiers()),
            "Spring AI changed WebFluxSseClientTransport." + HOOK + ", which ObservedSseTransport overrides: "
                + "adapt the wrapper, or move the bridge to Streamable HTTP and retire it");
        assertEquals(Flux.class, hook.getReturnType(),
            "WebFluxSseClientTransport." + HOOK + " no longer returns the event Flux the wrapper observes");
        Method override = ObservedSseTransport.class.getDeclaredMethod(HOOK);
        assertEquals(hook.getReturnType(), override.getReturnType());
    }

    @Test
    void theEndOfTheStreamIsReportedOnceAsACleanClose() throws InterruptedException {
        var transport = new ObservedSseTransport(
            WebClient.builder().baseUrl("http://127.0.0.1:" + backend.getAddress().getPort()),
            McpJsonDefaults.getMapper(), SSE_PATH, cause -> {
                failure.set(cause);
                ends.incrementAndGet();
                ended.countDown();
            });

        connection = transport.connect(message -> message).subscribe();

        assertTrue(ended.await(DEADLINE_SECONDS, TimeUnit.SECONDS),
            "the wrapper was not told the stream ended: the hook is no longer called by connect");
        assertNull(failure.get(), "a stream that closed on its own carries no failure");
        assertEquals(1, ends.get());
    }
}
