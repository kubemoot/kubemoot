package ai.kubemoot.placement;

import ai.kubemoot.agent.modelserver.CallPlanner;
import ai.kubemoot.agent.modelserver.PlacementWire;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.node.ObjectNode;
import jakarta.ws.rs.core.Response;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import static ai.kubemoot.placement.PlacementFixture.MODEL;
import static ai.kubemoot.placement.PlacementFixture.SERVER;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * A request that names its models and the token counts only, as the agent sidecar sends it: the service
 * resolves the footprint from its servers' state and the KV need from the tokens, so the call is placed.
 */
class SidecarShapedRequestTest {

    private static final String MODELS = "models";
    private static final long PROMPT_TOKENS = 500L;
    private static final long MAX_OUTPUT_TOKENS = 256L;

    private PlacementFixture f;

    @BeforeEach
    void setUp() {
        f = new PlacementFixture();
        f.publishWarmServer();
    }

    private static ObjectNode sidecarBody(String model) {
        ObjectNode n = PlacementFixture.identity("a");
        n.put("threadId", "t");
        n.put("promptTokens", PROMPT_TOKENS);
        n.put("maxOutputTokens", MAX_OUTPUT_TOKENS);
        n.put("mayUnload", true);
        n.putArray(MODELS).addObject().put("name", model);
        return n;
    }

    @Test
    void aRequestWithNoFootprintIsPlacedOnTheServerThatHoldsTheModel() {
        Response r = f.resource.place(sidecarBody(MODEL));

        assertEquals(200, r.getStatus());
        assertEquals(SERVER, ((JsonNode) r.getEntity()).path("server").asText());
    }

    @Test
    void aPlanWithNoFootprintHoldsATicket() {
        assertEquals(202, f.resource.plan("t", sidecarBody(MODEL)).getStatus());
        assertEquals(1, f.tickets.activeCountFor(SERVER));
    }

    @Test
    void theFootprintAndTheKvNeedAreResolvedFromTheServersAndTheTokens() {
        var request = PlacementWire.requestFrom(sidecarBody(MODEL));
        CallPlanner.PlacementRequest placement = request.toPlacementRequest(f.selector.readState());

        assertEquals(10_000L, placement.footprint().applyAsLong(MODEL));
        long kvWithOutput = placement.kv().applyAsLong(MODEL);
        assertTrue(kvWithOutput > 0, "the KV term comes from the tokens");

        ObjectNode promptOnly = sidecarBody(MODEL);
        promptOnly.remove("maxOutputTokens");
        long kvPromptOnly = PlacementWire.requestFrom(promptOnly).toPlacementRequest(f.selector.readState())
                .kv().applyAsLong(MODEL);
        assertTrue(kvWithOutput >= kvPromptOnly, "the generation cap adds to the need");
    }

    @Test
    void aModelNoServerReportsAndNoNameSizesIsRefusedAsUnknownNotBusy() {
        Response r = f.resource.place(sidecarBody("mystery"));

        assertEquals(409, r.getStatus());
        assertEquals("unknown_footprint", ((JsonNode) r.getEntity()).path("code").asText());
        assertTrue(f.table.scan("rig0__").isEmpty(), "a refused call holds nothing");
    }

    @Test
    void aFootprintOrKvNeedTheCallerStatesIsKept() {
        ObjectNode body = sidecarBody(MODEL);
        ObjectNode model = (ObjectNode) body.path(MODELS).get(0);
        model.put("footprintMiB", 7_000).put("kvMiB", 123);
        CallPlanner.PlacementRequest placement = PlacementWire.requestFrom(body)
                .toPlacementRequest(f.selector.readState());

        assertEquals(7_000L, placement.footprint().applyAsLong(MODEL));
        assertEquals(123L, placement.kv().applyAsLong(MODEL));
    }
}
