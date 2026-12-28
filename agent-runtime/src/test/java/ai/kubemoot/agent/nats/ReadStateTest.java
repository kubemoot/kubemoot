package ai.kubemoot.agent.nats;

import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Optional;
import java.util.OptionalLong;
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
    void aReaderTakesSeveralTasksAtOnceAndOneMoreWaitsForARoom() {
        var four = List.of(task(1), task(2), task(3), task(4));
        var state = new ReadState();
        assertTrue(state.claim("EVALUATING", "quiet"));
        state.decided(0, four);

        assertEquals(four.subList(0, ReadingOrder.AT_ONCE), state.startable());
        four.subList(0, ReadingOrder.AT_ONCE).forEach(t -> state.markSent(t.id()));
        assertEquals(List.of(), state.startable(), "the fourth waits");
        assertEquals(List.of("r-1", "r-2", "r-3"), state.sentTasks("compute"));

        assertTrue(state.close("r-2", Set.of()));

        assertEquals(List.of(four.get(3)), state.startable(), "and starts when one ends");
    }

    @Test
    void eachSentTaskHasItsOwnDeadline() {
        var state = decided();
        state.markSent(FIRST.id());
        state.markSent(SECOND.id());
        state.dueBy(FIRST.id(), 100);
        state.dueBy(SECOND.id(), 200);
        state.dueBy(OTHER.id(), 5);
        assertEquals(OptionalLong.of(200), state.latestDeadline("compute"));
        assertEquals(OptionalLong.empty(), state.latestDeadline("analyst"), "an unsent task has none");

        state.stillWorking("compute", FIRST.id(), 300);
        assertEquals(List.of(SECOND), state.overdue(250), "only the task that was not heard from");
        state.stillWorking("analyst", SECOND.id(), 900);
        assertEquals(List.of(SECOND), state.overdue(250), "another agent's signal moves nothing");
        state.stillWorking("compute", "", 400);
        assertEquals(List.of(), state.overdue(350), "a signal that names no task counts for all");

        var copy = new ReadState();
        copy.copyFrom(state);
        assertEquals(List.of(FIRST, SECOND), copy.overdue(500));
        state.close(FIRST.id(), Set.of());
        state.close(SECOND.id(), Set.of());
        assertEquals(OptionalLong.empty(), state.latestDeadline("compute"));
    }

    @Test
    void theRoundIsOverOnceWhenItsDecisionIsMadeAndNothingIsOpen() {
        var state = new ReadState();
        assertFalse(state.takeRoundOver(), "no decision yet");
        assertTrue(state.claim("EVALUATING", "quiet"));
        assertFalse(state.takeRoundOver(), "deciding");
        state.decided(0, List.of(FIRST, OTHER));
        assertFalse(state.takeRoundOver(), "tasks are open");
        assertEquals(2, state.askedTasks());
        assertEquals(2, state.askedReaders());
        state.markSent(FIRST.id());
        state.markSent(OTHER.id());
        state.close(FIRST.id(), Set.of());
        state.close(OTHER.id(), Set.of());

        assertTrue(state.takeRoundOver());
        assertFalse(state.takeRoundOver(), "once");
        state.newQuestion();
        assertEquals(0, state.askedTasks());
    }

    private static ReadingTask task(int n) {
        return new ReadingTask("r-" + n, "compute", List.of("a/" + n + "-t"), "x");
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
