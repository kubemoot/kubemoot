package kubemoot.ai.mcpgateway.service;

import io.modelcontextprotocol.client.McpAsyncClient;
import io.modelcontextprotocol.client.McpClient;
import io.modelcontextprotocol.spec.McpClientTransport;
import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import org.junit.jupiter.api.Test;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.core.publisher.Mono;

import java.lang.reflect.Field;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertSame;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/**
 * A failed session is the only one dropped. Two requests that fail on the same lost session each drop
 * it, and the second must not drop the replacement the first one's request already opened.
 */
class McpClientManagerSessionDropTest {

    private static final String SERVER = "wx";

    private final McpClientManager manager =
        new McpClientManager(new McpGatewayProperties(), WebClient.builder(), new ObjectMapper());
    private final Map<String, McpAsyncClient> sessions = sessionsOf(manager);

    @SuppressWarnings("unchecked")
    private static Map<String, McpAsyncClient> sessionsOf(McpClientManager manager) {
        try {
            Field field = McpClientManager.class.getDeclaredField("sessions");
            field.setAccessible(true);
            return (Map<String, McpAsyncClient>) field.get(manager);
        } catch (ReflectiveOperationException e) {
            throw new AssertionError("McpClientManager no longer keeps its sessions in a field named sessions", e);
        }
    }

    private static McpClientTransport transport() {
        McpClientTransport transport = mock(McpClientTransport.class);
        when(transport.closeGracefully()).thenReturn(Mono.empty());
        when(transport.protocolVersions()).thenReturn(List.of("2025-03-26"));
        return transport;
    }

    private static McpAsyncClient client(McpClientTransport transport) {
        return McpClient.async(transport).build();
    }

    @Test
    void theFailedSessionIsRemovedAndClosed() {
        McpClientTransport failedTransport = transport();
        McpAsyncClient failed = client(failedTransport);
        sessions.put(SERVER, failed);

        manager.dropSession(SERVER, failed);

        assertTrue(sessions.isEmpty());
        verify(failedTransport).closeGracefully();
    }

    @Test
    void twoFailuresOnTheSameLostSessionLeaveTheReplacementInPlace() {
        McpClientTransport lostTransport = transport();
        McpClientTransport replacementTransport = transport();
        McpAsyncClient lost = client(lostTransport);
        McpAsyncClient replacement = client(replacementTransport);
        sessions.put(SERVER, lost);

        manager.dropSession(SERVER, lost);   // the first request to fail drops the lost session
        sessions.put(SERVER, replacement);    // and its reconnect opens the replacement
        manager.dropSession(SERVER, lost);   // the second request to fail names the same lost session

        assertSame(replacement, sessions.get(SERVER), "the replacement is not dropped");
        verify(replacementTransport, never()).closeGracefully();
    }

    @Test
    void aFailureWithNoSessionDropsNothing() {
        McpAsyncClient current = client(transport());
        sessions.put(SERVER, current);

        manager.dropSession(SERVER, null);

        assertSame(current, sessions.get(SERVER));
    }

    @Test
    void twoThreadsFailingOnTheSameSessionReconnectOnlyOnce() throws Exception {
        McpClientTransport lostTransport = transport();
        McpAsyncClient lost = client(lostTransport);
        for (int round = 0; round < 50; round++) {
            sessions.put(SERVER, lost);
            CountDownLatch go = new CountDownLatch(1);
            ExecutorService pool = Executors.newFixedThreadPool(2);
            try {
                List<Future<Mono<Void>>> results = new ArrayList<>();
                for (int i = 0; i < 2; i++) {
                    results.add(pool.submit(() -> {
                        go.await();
                        return manager.replaceSession(SERVER, lost);
                    }));
                }
                go.countDown();
                long reconnects = 0;
                for (Future<Mono<Void>> result : results) {
                    reconnects += result.get() == Mono.<Void>empty() ? 0 : 1;
                }
                assertEquals(1, reconnects, "only the request that removed the failed session reconnects");
                assertTrue(sessions.isEmpty(), "no third session and no newer one closed");
            } finally {
                pool.shutdownNow();
            }
        }
    }

    @Test
    void aFailureOnASessionAlreadyReplacedKeepsTheReplacementAndDoesNotReconnect() {
        McpClientTransport replacementTransport = transport();
        McpAsyncClient lost = client(transport());
        McpAsyncClient replacement = client(replacementTransport);
        sessions.put(SERVER, replacement);

        assertSame(Mono.<Void>empty(), manager.replaceSession(SERVER, lost));

        assertSame(replacement, sessions.get(SERVER));
        verify(replacementTransport, never()).closeGracefully();
    }
}
