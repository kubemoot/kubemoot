package kubemoot.ai.mcpgateway.controller;

import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.authz.CallerRegistry;
import org.junit.jupiter.api.Test;
import org.springframework.http.HttpStatus;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The operator's registry route: a good body replaces the registry, a bad one is a 400 that changes nothing. */
class CallerRegistryControllerTest {

    private final ObjectMapper mapper = new ObjectMapper();
    private final CallerRegistry registry = new CallerRegistry();
    private final CallerRegistryController controller = new CallerRegistryController(registry);

    @Test
    void aGoodBodyReplacesTheRegistryAndSaysHowManyCallersItHolds() throws Exception {
        var reply = controller.replace(mapper.readTree(
            "{\"callers\":[{\"namespace\":\"n\",\"serviceAccount\":\"a\",\"agents\":[{}]}]}"));
        assertEquals(HttpStatus.OK, reply.getStatusCode());
        assertEquals(1, reply.getBody().get("callers"));
        assertTrue(registry.ready());
    }

    @Test
    void aBadBodyIs400AndTheRegistryIsStillNotReady() throws Exception {
        var reply = controller.replace(mapper.readTree("{\"callers\":\"none\"}"));
        assertEquals(HttpStatus.BAD_REQUEST, reply.getStatusCode());
        assertFalse(registry.ready());
    }
}
