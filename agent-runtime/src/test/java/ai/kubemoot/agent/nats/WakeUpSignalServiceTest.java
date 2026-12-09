package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.config.AgentProperties;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.nats.client.Connection;
import org.junit.jupiter.api.Test;
import org.mockito.Answers;

import java.time.Duration;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/** A scaled-from-zero agent that starts while NATS is down sends its wake-up signals once NATS is back. */
class WakeUpSignalServiceTest {

    private static WakeUpSignalService service(NatsConnectionProvider natsProvider) {
        var props = mock(AgentProperties.class, Answers.RETURNS_DEEP_STUBS);
        when(props.discuss().coordinator()).thenReturn(false);
        when(props.agentName()).thenReturn("agent-a");
        return new WakeUpSignalService(natsProvider, props, new ObjectMapper());
    }

    @Test
    void signalWhenConnected_isFalseWhileNatsIsDown() {
        var natsProvider = mock(NatsConnectionProvider.class);
        when(natsProvider.getConnection()).thenReturn(null);

        assertFalse(service(natsProvider).signalWhenConnected());
    }

    @Test
    void wakingIsSentBeforeReady_andOncePerLateConnect() throws Exception {
        var natsProvider = mock(NatsConnectionProvider.class);
        var conn = mock(Connection.class);
        var scope = mock(CrewScope.class);
        when(natsProvider.scope()).thenReturn(scope);
        when(scope.lifecycleSubject(anyString(), anyString())).thenAnswer(inv -> "lifecycle." + inv.getArgument(0));
        when(natsProvider.getConnection()).thenReturn(null, conn);
        var service = service(natsProvider);

        assertFalse(service.signalWhenConnected(), "no connection yet: nothing is sent");
        org.mockito.Mockito.verify(conn, org.mockito.Mockito.never()).publish(anyString(), any(byte[].class));
        assertTrue(service.signalWhenConnected());

        var order = org.mockito.Mockito.inOrder(conn);
        order.verify(conn).publish(org.mockito.ArgumentMatchers.eq("lifecycle.waking"), any(byte[].class));
        order.verify(conn).publish(org.mockito.ArgumentMatchers.eq("lifecycle.ready"), any(byte[].class));
        org.mockito.Mockito.verify(conn, org.mockito.Mockito.times(2)).publish(anyString(), any(byte[].class));
    }

    @Test
    void onStart_sendsWakingAndReadyOnceNatsComesUp_afterStartingWithItDown() throws Exception {
        var natsProvider = mock(NatsConnectionProvider.class);
        var conn = mock(Connection.class);
        var scope = mock(CrewScope.class);
        var sent = new CountDownLatch(2);
        when(natsProvider.isConfigured()).thenReturn(true);
        when(natsProvider.scope()).thenReturn(scope);
        when(scope.lifecycleSubject(anyString(), anyString())).thenAnswer(inv -> "lifecycle." + inv.getArgument(0));
        org.mockito.Mockito.doAnswer(inv -> {
            sent.countDown();
            return null;
        }).when(conn).publish(anyString(), any(byte[].class));
        when(natsProvider.getConnection()).thenReturn(null, null, null, conn);
        var service = service(natsProvider);
        service.setConnectRetryForTest(new SubscribeRetry("test", Duration.ofMillis(1), Duration.ofMillis(2)));
        try {
            service.onStart(new io.quarkus.runtime.StartupEvent());
            assertTrue(sent.await(10, TimeUnit.SECONDS), "no waking and ready signals after NATS came up");
        } finally {
            service.stopRetrying();
        }
    }
}
