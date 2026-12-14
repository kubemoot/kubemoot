package ai.kubemoot.placement;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.node.ObjectNode;
import jakarta.ws.rs.core.Response;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Tag;
import org.junit.jupiter.api.Test;

import static ai.kubemoot.placement.PlacementFixture.M;
import static ai.kubemoot.placement.PlacementFixture.MODEL;
import static ai.kubemoot.placement.PlacementFixture.SERVER;
import static ai.kubemoot.placement.PlacementFixture.body;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The budget on the placement endpoints: a refusal before placing, and use added from outcomes. */
@Tag("short")
class MootBudgetMeterTest {

    private PlacementFixture f;

    @BeforeEach
    void setUp() {
        f = new PlacementFixture();
        f.publishWarmServer();
    }

    private ObjectNode outcome(long prompt, long completion, long durationMs) {
        ObjectNode n = M.createObjectNode();
        n.put("namespace", "crew-ns");
        n.put("server", SERVER);
        n.put("model", MODEL);
        n.put("durationMs", durationMs);
        n.put("ok", true);
        if (prompt >= 0) {
            n.put("promptTokens", prompt);
        }
        if (completion >= 0) {
            n.put("completionTokens", completion);
        }
        return n;
    }

    @Test
    void aCallIsRefusedBeforeItIsPlaced_withTheDimensionTheFiguresAndTheResetTime() {
        f.budgetStore.putLimits("crew-ns", "{\"windowMs\":3600000,\"tokens\":100}");
        f.resource.outcomes(outcome(60, 40, 5));

        Response r = f.resource.place(body("triager"));

        assertEquals(409, r.getStatus());
        JsonNode refusal = (JsonNode) r.getEntity();
        assertEquals("budget_exhausted", refusal.path("code").asText());
        assertEquals("tokens", refusal.path("dimension").asText());
        assertEquals(100, refusal.path("used").asLong());
        assertEquals(100, refusal.path("limit").asLong());
        assertEquals(java.time.Instant.ofEpochMilli(f.now[0] + 3_600_000L).toString(), refusal.path("resetsAt").asText());
        assertTrue(refusal.path("reason").asText().contains("tokens"));
        assertTrue(f.table.scan("rig0__").isEmpty(), "no ticket is claimed for a refused call");
    }

    @Test
    void aMootWithNoLimitsIsPlacedAsBefore() {
        f.resource.outcomes(outcome(1_000_000, 1_000_000, 5));

        assertEquals(200, f.resource.place(body("triager")).getStatus());
        assertEquals(null, f.budgetStore.text("crew-ns.used"));
    }

    @Test
    void anOutcomeWithoutTheServersTokenCountsAddsNoTokens() {
        f.budgetStore.putLimits("crew-ns", "{\"windowMs\":3600000,\"tokens\":100}");

        f.resource.outcomes(outcome(-1, -1, 5));

        assertEquals(null, f.budgetStore.text("crew-ns.used"));
        assertEquals(200, f.resource.place(body("triager")).getStatus());
    }

    @Test
    void theAcceleratorSecondsAreTheCallsDuration() {
        f.budgetStore.putLimits("crew-ns", "{\"windowMs\":3600000,\"acceleratorMs\":2000}");

        f.resource.outcomes(outcome(-1, -1, 2_500));

        Response r = f.resource.place(body("triager"));
        assertEquals(409, r.getStatus());
        assertEquals("acceleratorSeconds", ((JsonNode) r.getEntity()).path("dimension").asText());
    }

    @Test
    void anUnreadableBucketNeverStopsACall() {
        f.budgetStore.putLimits("crew-ns", "{\"windowMs\":3600000,\"tokens\":1}");
        f.budgetStore.fail();

        assertEquals(200, f.resource.place(body("triager")).getStatus());
        assertEquals(204, f.resource.outcomes(outcome(5, 5, 5)).getStatus());
    }

    @Test
    void theWindowEndingLetsCallsThroughAgain() {
        f.budgetStore.putLimits("crew-ns", "{\"windowMs\":3600000,\"tokens\":10}");
        f.resource.outcomes(outcome(10, 0, 1));
        assertEquals(409, f.resource.place(body("triager")).getStatus());

        f.now[0] += 3_600_000L;

        assertEquals(200, f.resource.place(body("triager")).getStatus());
    }
}
