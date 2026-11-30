package kubemoot.ai.mcpgateway.service;

import org.junit.jupiter.api.Test;

import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** Splitting a {@code server__tool} name back into its server and tool. */
class ToolNamesTest {

    @Test
    void aNullNameStandsForNoServerAndTool() {
        assertEquals(Optional.empty(), ToolNames.split(null));
    }

    @Test
    void aQualifiedNameSplitsAtTheFirstSeparator() {
        assertArrayEquals(new String[] {"srv", "tool__x"}, ToolNames.split("srv__tool__x").orElseThrow());
    }

    @Test
    void aBareOrIncompleteNameStandsForNothing() {
        for (String name : new String[] {"tool", "__tool", "srv__", ""}) {
            assertTrue(ToolNames.split(name).isEmpty(), name);
        }
    }
}
