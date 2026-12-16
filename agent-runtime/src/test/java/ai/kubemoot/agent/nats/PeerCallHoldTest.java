package ai.kubemoot.agent.nats;

import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The calls a thread made to other crews and has no outcome for: they hold the thread, and nothing but state ends it. */
class PeerCallHoldTest {

    private static final String CALL = "thread-1-c0";

    @Test
    void aCallBeganHoldsTheThreadAndIsNoEvidence() {
        var hold = new PeerCallHold();
        assertFalse(hold.holding());

        assertTrue(hold.apply(CALL, PeerCallHold.CALLING));

        assertTrue(hold.holding());
        assertEquals(1, hold.outstanding());
    }

    @Test
    void anyOutcomeOfTheCallReleasesItAndIsEvidence() {
        for (String outcome : new String[] {"settled", "refused", "failed", "unavailable", "canceled"}) {
            var hold = new PeerCallHold();
            hold.apply(CALL, PeerCallHold.CALLING);

            assertFalse(hold.apply(CALL, outcome), outcome + " is an answer for the table");

            assertFalse(hold.holding(), outcome);
        }
    }

    @Test
    void theThreadIsHeldUntilEveryCallHasItsOutcome() {
        var hold = new PeerCallHold();
        hold.apply("c0", PeerCallHold.CALLING);
        hold.apply("c1", PeerCallHold.CALLING);

        hold.apply("c0", "settled");
        assertTrue(hold.holding(), "the second call has no outcome");

        hold.apply("c1", "unavailable");
        assertFalse(hold.holding());
    }

    @Test
    void anOutcomeOfAnUnknownCallAndARepeatedBeginningChangeNothingWrong() {
        var hold = new PeerCallHold();
        hold.apply("never-began", "settled");
        assertFalse(hold.holding());

        hold.apply(CALL, PeerCallHold.CALLING);
        hold.apply(CALL, PeerCallHold.CALLING);
        assertEquals(1, hold.outstanding(), "a message read twice (a replay) is one call");
        hold.apply(CALL, "settled");
        assertFalse(hold.holding());
    }

    @Test
    void aMessageWithNoRequestIdHoldsNothing() {
        var hold = new PeerCallHold();
        assertTrue(hold.apply(null, PeerCallHold.CALLING));
        assertTrue(hold.apply("", PeerCallHold.CALLING));
        assertFalse(hold.holding(), "a message the door did not name a call by cannot be released, so it holds nothing");
    }
}
