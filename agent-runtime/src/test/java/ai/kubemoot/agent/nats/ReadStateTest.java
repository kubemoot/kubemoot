package ai.kubemoot.agent.nats;

import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Optional;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The one decision of a thread, the order tasks go out in, and what ends them. */
class ReadStateTest {

    private static final ReadingTask FIRST = new ReadingTask("reading-1", "compute", List.of("a/1-t"), "x");
    private static final ReadingTask SECOND = new ReadingTask("reading-2", "compute", List.of("a/2-t"), "y");
    private static final ReadingTask OTHER = new ReadingTask("reading-3", "analyst", List.of("a/3-t"), "z");

    private static ReadState decided() {
        var state = new ReadState();
        assertTrue(state.claim("EVALUATING", "quiet"));
        state.decided(0, List.of(FIRST, SECOND, OTHER));
        return state;
    }

    @Test
    void aThreadTakesOneDecisionAndReleasingGivesItBack() {
        var state = new ReadState();
        assertTrue(state.claim("EVALUATING", "quiet"));
        assertTrue(state.inProgress(), "deciding holds the settlement");
        assertFalse(state.claim("REVIEW", "quiet"));
        state.release();
        assertFalse(state.inProgress());
        assertTrue(state.claim("REVIEW", "quiet"));
    }

    @Test
    void oneTaskPerReaderGoesOutAtATime() {
        var state = decided();
        assertEquals(List.of(FIRST, OTHER), state.startable());
        state.markSent(FIRST.id());
        state.markSent(OTHER.id());
        assertEquals(List.of(), state.startable());

        assertTrue(state.close(FIRST.id(), Set.of("a/1-t")));

        assertEquals(List.of(SECOND), state.startable());
    }

    @Test
    void onlyASentOpenTaskCloses() {
        var state = decided();
        assertFalse(state.close(FIRST.id(), Set.of("a/1-t")), "not sent yet");
        state.markSent(FIRST.id());
        assertTrue(state.isOpenTo(FIRST.id(), "compute"));
        assertFalse(state.isOpenTo(FIRST.id(), "analyst"));
        assertFalse(state.isOpenTo("", "compute"));
        assertTrue(state.close(FIRST.id(), Set.of()));
        assertFalse(state.close(FIRST.id(), Set.of("a/1-t")), "a repeat changes nothing");
        assertEquals(Set.of(), state.readKeys());
    }

    @Test
    void whatAReaderOpenedWithoutReportingIsNotReadUnlessAnotherReportsIt() {
        var state = decided();
        assertFalse(state.closeWithoutFinding(FIRST.id(), Set.of("a/1-t")), "not sent yet");
        state.markSent(FIRST.id());
        state.markSent(OTHER.id());

        assertTrue(state.closeWithoutFinding(FIRST.id(), Set.of("a/1-t", "a/3-t")));

        assertEquals(Set.of(), state.readKeys());
        assertEquals(Set.of("a/1-t", "a/3-t"), state.silentKeys());
        assertTrue(state.close(OTHER.id(), Set.of("a/3-t")));
        assertEquals(Set.of("a/1-t"), state.silentKeys());
        var copy = new ReadState();
        copy.copyFrom(state);
        assertEquals(Set.of("a/1-t"), copy.silentKeys());
    }

    @Test
    void theSettlementIsTakenOnceAfterTheLastReadingAndInItsOwnPhase() {
        var state = new ReadState();
        state.claim("EVALUATING", "quiet");
        state.decided(0, List.of(FIRST));
        state.markSent(FIRST.id());
        assertEquals(Optional.empty(), state.takeSettled("EVALUATING"));
        state.close(FIRST.id(), Set.of());

        assertEquals(Optional.empty(), state.takeSettled("REVIEW"));
        assertEquals(Optional.of("quiet"), state.takeSettled("EVALUATING"));
        assertEquals(Optional.empty(), state.takeSettled("EVALUATING"));
    }

    @Test
    void aReopenDropsWhatIsOpenAndKeepsTheDecisionTaken() {
        var state = decided();
        state.markSent(FIRST.id());

        state.dropOpen();

        assertFalse(state.inProgress());
        assertTrue(state.decided());
        assertEquals(Optional.empty(), state.takeSettled("EVALUATING"));
    }

    @Test
    void aCopyHoldsTheSameRound() {
        var state = decided();
        state.markSent(FIRST.id());
        var copy = new ReadState();

        copy.copyFrom(state);

        assertEquals(state.unanswered(), copy.unanswered());
        assertEquals(state.startable(), copy.startable());
        assertTrue(copy.decided());
    }

    @Test
    void onlyKeysThatBelongToTheTaskCount() {
        var state = new ReadState();
        state.keyPrefix("ns/crew/t/");
        state.claim("EVALUATING", "quiet");
        state.decided(0, List.of(new ReadingTask("r1", "compute", List.of("a/001-x", "b/*-y"), "")));

        assertEquals(java.util.Set.of("a/001-x", "b/002-y"),
                state.readBy("r1", List.of("ns/crew/t/a/001-x", "b/002-y", "c/001-z", "other/t/a/001-x")));
        assertEquals(java.util.Set.of("a/001-x"), state.readBy("r1", List.of("a/*-x")),
                "a read pattern counts the task's keys it covers");
        assertTrue(state.readBy("unknown", List.of("a/001-x")).isEmpty());
    }

    @Test
    void aNewQuestionHasADecisionOfItsOwnAndRefusesTheOldOne() {
        var state = new ReadState();
        state.claim("EVALUATING", "quiet");
        state.newQuestion();

        assertFalse(state.decided(), "the new question has not decided");
        assertFalse(state.decided(0, List.of(new ReadingTask("r1", "compute", List.of("k"), ""))));
        assertFalse(state.inProgress());
        assertTrue(state.claim("EVALUATING", "quiet"));
        assertFalse(state.claim("REVIEW", "quiet"), "once within the question");
    }

    @Test
    void aNewQuestionWaitsForAConclusionInProgressAndAnOldOneIsNotConcluded() throws Exception {
        var state = new ReadState();
        state.claim("EVALUATING", "quiet");
        var reopen = new Thread(state::newQuestion);

        assertTrue(state.whileAsking(0, () -> {
            reopen.start();
            while (reopen.getState() != Thread.State.BLOCKED) {
                Thread.onSpinWait();
            }
            assertEquals(0, state.question(), "the reply cannot reopen the thread half way");
        }));
        reopen.join();

        assertEquals(1, state.question());
        assertFalse(state.whileAsking(0, () -> org.junit.jupiter.api.Assertions.fail("concluded late")));
    }
}
