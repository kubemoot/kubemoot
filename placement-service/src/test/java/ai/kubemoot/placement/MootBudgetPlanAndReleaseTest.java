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
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * The budget on the plan made at selection, on taking it, and on the usage a release reports: a Moot
 * over its limit plans and takes nothing, and every report of a finished call is counted.
 */
@Tag("short")
class MootBudgetPlanAndReleaseTest {

    private static final String LIMITS = "crew-ns.limits";
    private static final String USED = "crew-ns.used";

    private PlacementFixture f;

    @BeforeEach
    void setUp() {
        f = new PlacementFixture();
        f.publishWarmServer();
    }

    private ObjectNode plan(String thread) {
        ObjectNode n = body("planner", thread, MODEL, 10_000, 500, true);
        n.putArray("candidates").add(MODEL);
        return n;
    }

    private void exhaust() {
        f.budgetStore.putLimits("crew-ns", "{\"windowMs\":3600000,\"tokens\":10}");
        ObjectNode o = M.createObjectNode().put("namespace", "crew-ns").put("server", SERVER).put("durationMs", 1);
        o.put("promptTokens", 10);
        f.resource.outcomes(o);
    }

    private String placeTicket() {
        Response r = f.resource.place(body("caller"));
        assertEquals(200, r.getStatus());
        return ((JsonNode) r.getEntity()).path("ticket").path("ticketId").asText();
    }

    @Test
    void aPlanForAMootOverItsBudgetClaimsNothingAndIsRefusedWithTheBudgetBody() {
        exhaust();

        Response r = f.resource.plan("thread-1", plan("thread-1"));

        assertEquals(409, r.getStatus());
        JsonNode refusal = (JsonNode) r.getEntity();
        assertEquals("budget_exhausted", refusal.path("code").asText());
        assertEquals("tokens", refusal.path("dimension").asText());
        assertEquals(0, f.tickets.activeCountFor(SERVER), "a refused plan holds no ticket and loads no model");
    }

    @Test
    void aPlanForAnUnmeteredMootIsAcceptedAsBefore() {
        assertEquals(202, f.resource.plan("thread-2", plan("thread-2")).getStatus());
        assertEquals(1, f.tickets.activeCountFor(SERVER));
    }

    @Test
    void takingAPlanAfterTheBudgetRanOutGivesTheClaimBackAndRefuses() {
        assertEquals(202, f.resource.plan("thread-3", plan("thread-3")).getStatus());
        exhaust();

        Response r = f.resource.take("thread-3", PlacementFixture.identity("planner"));

        assertEquals(409, r.getStatus());
        assertEquals("budget_exhausted", ((JsonNode) r.getEntity()).path("code").asText());
        assertEquals(0, f.tickets.activeCountFor(SERVER), "the plan's ticket is released");
        f.budgetStore.remove(LIMITS);
        assertEquals(204, f.resource.take("thread-3", PlacementFixture.identity("planner")).getStatus(),
                "the plan is gone, so the call is placed afresh");
    }

    @Test
    void aReleaseCountsTheCallsUsageAgainstTheNamespaceThatClaimedTheTicket() {
        f.budgetStore.putLimits("crew-ns", "{\"windowMs\":3600000,\"tokens\":100,\"acceleratorMs\":60000}");
        String ticket = placeTicket();

        ObjectNode release = M.createObjectNode().put("ticket", ticket).put("ok", true);
        release.put("promptTokens", 60).put("completionTokens", 40).put("durationMs", 1500);
        assertEquals(204, f.resource.release(release).getStatus());

        String used = f.budgetStore.text(USED);
        assertTrue(used.contains("\"tokens\":100"), used);
        assertTrue(used.contains("\"acceleratorMs\":1500"), used);
        assertEquals(409, f.resource.place(body("next")).getStatus(), "the released call used the whole budget");
    }

    @Test
    void aSecondReleaseOfTheSameTicketCountsNothingMore() {
        f.budgetStore.putLimits("crew-ns", "{\"windowMs\":3600000,\"tokens\":1000}");
        String ticket = placeTicket();
        ObjectNode release = M.createObjectNode().put("ticket", ticket).put("promptTokens", 7);

        f.resource.release(release);
        f.resource.release(release);

        assertTrue(f.budgetStore.text(USED).contains("\"tokens\":7"), f.budgetStore.text(USED));
    }

    @Test
    void aReleaseOfATicketThisProcessDidNotClaimUsesTheNamespaceTheCallerNames() {
        f.budgetStore.putLimits("crew-ns", "{\"windowMs\":3600000,\"tokens\":1000}");

        ObjectNode release = M.createObjectNode().put("ticket", "claimed-before-a-leader-switch")
                .put("namespace", "crew-ns").put("promptTokens", 5).put("completionTokens", 6);
        assertEquals(204, f.resource.release(release).getStatus());

        assertTrue(f.budgetStore.text(USED).contains("\"tokens\":11"), f.budgetStore.text(USED));
    }

    @Test
    void aRepeatedReleaseThatNamesTheNamespaceStillCountsOnce() {
        f.budgetStore.putLimits("crew-ns", "{\"windowMs\":3600000,\"tokens\":1000}");
        String ticket = placeTicket();
        ObjectNode release = M.createObjectNode().put("ticket", ticket).put("namespace", "crew-ns")
                .put("promptTokens", 7);

        f.resource.release(release);
        f.resource.release(release);

        assertTrue(f.budgetStore.text(USED).contains("\"tokens\":7"), f.budgetStore.text(USED));
    }

    @Test
    void aReleaseOfAnUnknownTicketThatNamesNoNamespaceCountsNothing() {
        f.budgetStore.putLimits("crew-ns", "{\"windowMs\":3600000,\"tokens\":1000}");

        f.resource.release(M.createObjectNode().put("ticket", "never-held").put("promptTokens", 9));

        assertNull(f.budgetStore.text(USED));
    }

    @Test
    void aReleaseThatReportsNoUsageAddsNothing() {
        f.budgetStore.putLimits("crew-ns", "{\"windowMs\":3600000,\"tokens\":1000}");
        String ticket = placeTicket();

        f.resource.release(M.createObjectNode().put("ticket", ticket));

        assertNull(f.budgetStore.text(USED));
    }

    @Test
    void anOutcomeFromACallThatSkippedPlacementNamesNoServerAndIsStillCounted() {
        f.budgetStore.putLimits("crew-ns", "{\"windowMs\":3600000,\"tokens\":100}");
        ObjectNode outcome = M.createObjectNode().put("namespace", "crew-ns").put("durationMs", 900)
                .put("promptTokens", 70).put("completionTokens", 30).put("ok", true);

        assertEquals(204, f.resource.outcomes(outcome).getStatus());

        assertTrue(f.budgetStore.text(USED).contains("\"tokens\":100"), f.budgetStore.text(USED));
        assertEquals(409, f.resource.place(body("next")).getStatus());
    }
}
