package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.nats.NatsConnectionProvider;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/** An agent is ready as soon as its own dependency is: no model is loaded or waited for first. */
class ChatControllerReadinessTest {

    private static ChatController controller(boolean configured, boolean available) {
        var nats = mock(NatsConnectionProvider.class);
        when(nats.isConfigured()).thenReturn(configured);
        when(nats.isAvailable()).thenReturn(available);
        var controller = new ChatController();
        controller.natsConnectionProvider = nats;
        return controller;
    }

    @Test
    void readyAtOnceWhenNatsIsConnected() {
        assertTrue(controller(true, true).isReady());
        assertTrue(controller(true, true).ready().ready());
    }

    @Test
    void notReadyWhileConfiguredNatsIsDown() {
        assertFalse(controller(true, false).isReady());
    }

    @Test
    void readyWhenNoNatsIsConfigured() {
        assertTrue(controller(false, false).isReady());
    }
}
