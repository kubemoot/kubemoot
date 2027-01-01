package kubemoot.ai.mcpgateway.controller;

import kubemoot.ai.mcpgateway.service.CallerScopes;
import org.junit.jupiter.api.Test;

import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/** The revision route answers the digest alone. */
class CallersControllerTest {

    @Test
    void answersTheRevisionTheGatewayHolds() {
        CallerScopes callers = mock(CallerScopes.class);
        when(callers.heldRevision()).thenReturn(CallerScopes.NO_REVISION);

        assertEquals(Map.of("revision", "none"), new CallersController(callers).revision());
    }
}
