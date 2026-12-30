package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.modelserver.BudgetExhaustedException;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The budget refusal as a failure cause: classified from its text, named by the coordinator, never another cause. */
class FailureCauseBudgetTest {

    private static BudgetExhaustedException exhausted() {
        return new BudgetExhaustedException("tokens", 1000, 1000, "2026-12-14T18:00:00Z");
    }

    @Test
    void anAgentClassifiesTheRefusalFromItsText() {
        assertEquals(Optional.of(FailureCause.BUDGET_EXHAUSTED), FailureCause.classify(exhausted().getMessage()));
        assertEquals("budget_exhausted", FailureCause.BUDGET_EXHAUSTED.id());
    }

    @Test
    void whenEveryAgentIsRefused_theAnswerNamesTheBudgetNotNoModel() {
        var cause = FailureCause.unanimous(List.of("budget_exhausted", "budget_exhausted")).orElseThrow();

        assertEquals(FailureCause.BUDGET_EXHAUSTED, cause);
        assertTrue(cause.answer().contains("the budget for this window is used up"), cause.answer());
    }

    @Test
    void anUnrelatedFailureIsNotTakenForTheBudget() {
        assertNull(BudgetExhaustedException.from(new RuntimeException("boom")));
        assertTrue(FailureCause.classify("connection refused").map(c -> c != FailureCause.BUDGET_EXHAUSTED).orElse(true));
    }
}
