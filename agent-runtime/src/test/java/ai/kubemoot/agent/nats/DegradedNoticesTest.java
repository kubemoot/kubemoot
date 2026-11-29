package ai.kubemoot.agent.nats;

import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The notice is said once per agent per discussion, and again only when the model used changes. */
class DegradedNoticesTest {

    private static final List<String> TOOLS = List.of("tool-calling");

    @Test
    void theNoticeUsesTheAgreedWording() {
        assertEquals("The capability worker asked for (reasoning, vision) could not be matched by the accelerators "
                        + "available in the cluster. Its work ran on a lesser model (m:4b), so quality may be lower "
                        + "and it may take longer.",
                DegradedNotices.text("worker", "m:4b", List.of("reasoning", "vision")));
    }

    @Test
    void anUnmetSizeIsWordedAsAModelOfAtLeastThatClass() {
        assertEquals("The capability worker asked for (a model of at least large) could not be matched by the "
                        + "accelerators available in the cluster. Its work ran on a lesser model (m:4b), so quality may "
                        + "be lower and it may take longer.",
                DegradedNotices.text("worker", "m:4b", List.of("size:large")));
    }

    @Test
    void unmetRequirementsAreWordedAsTheSharedFixtureSays() throws Exception {
        var doc = new com.fasterxml.jackson.databind.ObjectMapper().readTree(java.nio.file.Files.readString(
                java.nio.file.Path.of("..", "testdata", "degraded-candidates.json")));
        assertTrue(doc.path("descriptions").size() > 0);
        for (var d : doc.path("descriptions")) {
            var unmet = new java.util.ArrayList<String>();
            d.path("unmet").forEach(u -> unmet.add(u.asText()));
            assertEquals(d.path("text").asText(), DegradedNotices.describe(unmet), unmet.toString());
        }
    }

    @Test
    void aMissingToolCallingAddsThatTheFindingsAreUnverified() {
        String text = DegradedNotices.text("worker", "m:4b", TOOLS);
        assertTrue(text.endsWith("It had no tool-capable model, so its findings come from general knowledge and are unverified."), text);
        assertFalse(DegradedNotices.text("worker", "m:4b", List.of("reasoning")).contains("unverified"));
    }

    @Test
    void itIsSaidOncePerAgentPerThreadAndAgainOnlyWhenTheModelChanges() {
        var notices = new DegradedNotices();
        assertTrue(notices.textFor("t1", "a", "m1", TOOLS).isPresent());
        assertEquals(Optional.empty(), notices.textFor("t1", "a", "m1", TOOLS), "same model, same discussion");
        assertTrue(notices.textFor("t1", "b", "m1", TOOLS).isPresent(), "another agent is told on its own");
        assertTrue(notices.textFor("t2", "a", "m1", TOOLS).isPresent(), "another discussion is told on its own");
        assertTrue(notices.textFor("t1", "a", "m2", TOOLS).isPresent(), "the model changed");
        assertEquals(Optional.empty(), notices.textFor("t1", "a", "m2", TOOLS));
    }

    @Test
    void aTurnThatLacksNothingSaysNothingAndForgetsTheLastModel() {
        var notices = new DegradedNotices();
        assertTrue(notices.textFor("t1", "a", "m1", TOOLS).isPresent());
        assertTrue(notices.textFor("t1", "a", "m2", List.of()).isEmpty());
        assertTrue(notices.textFor("t1", "a", "m1", TOOLS).isPresent(), "degraded again on a model said before: the model used changed");
    }

    @Test
    void unexpectedInputsSayNothing() {
        var notices = new DegradedNotices();
        assertTrue(notices.textFor("t1", "a", "m1", null).isEmpty());
        assertTrue(notices.textFor("t1", "a", null, TOOLS).isEmpty());
        assertTrue(notices.textFor("t1", "a", " ", TOOLS).isEmpty());
    }

    @Test
    void aNoticeThatCouldNotBePublishedIsSaidAgainNextTurn() {
        var notices = new DegradedNotices();
        assertTrue(notices.textFor("t1", "a", "m1", TOOLS).isPresent());
        notices.retract("t1", "a", "m1");
        assertTrue(notices.textFor("t1", "a", "m1", TOOLS).isPresent(), "the table was never told");
        notices.retract("t1", "a", "other-model");
        assertTrue(notices.textFor("t1", "a", "m1", TOOLS).isEmpty(), "retracting another model changes nothing");
    }

    @Test
    void whatIsRememberedIsBounded() {
        var notices = new DegradedNotices();
        for (int i = 0; i < 5000; i++) {
            notices.textFor("t" + i, "a", "m", TOOLS);
        }
        assertTrue(notices.textFor("t4999", "a", "m", TOOLS).isEmpty(), "recent pairs are kept");
    }

    @Test
    void endingAThreadForgetsItsNotices() {
        var notices = new DegradedNotices();
        notices.textFor("t1", "a", "m1", TOOLS);
        notices.textFor("t2", "a", "m1", TOOLS);
        notices.forget("t1");
        assertTrue(notices.textFor("t1", "a", "m1", TOOLS).isPresent());
        assertTrue(notices.textFor("t2", "a", "m1", TOOLS).isEmpty(), "another thread is kept");
    }

    @Test
    void bothViewsOfTheThreadLabelTheNotice() {
        assertEquals("Notice from Kubemoot (kubemoot)".replace(" (kubemoot)", ""),
                DiscussionSubscriber.threadLabel("notice", "kubemoot").replace(" (kubemoot)", ""));
        assertEquals("[NOTICE FROM KUBEMOOT]", DiscussionOrchestrator.threadLabel("notice", "kubemoot"));
    }
}
