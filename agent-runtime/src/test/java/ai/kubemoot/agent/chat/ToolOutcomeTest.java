package ai.kubemoot.agent.chat;

import org.junit.jupiter.api.Test;

import java.util.List;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

class ToolOutcomeTest {

    @Test
    void aCallSucceededWhenThereAreMoreCallsThanErrors() {
        assertFalse(new ToolOutcome(0, List.of()).anyCallSucceeded());
        assertFalse(new ToolOutcome(1, List.of("a: boom")).anyCallSucceeded());
        assertTrue(new ToolOutcome(2, List.of("a: boom")).anyCallSucceeded());
    }
}
