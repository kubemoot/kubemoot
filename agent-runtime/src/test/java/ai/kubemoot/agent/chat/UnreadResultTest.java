package ai.kubemoot.agent.chat;

import org.junit.jupiter.api.Test;

import java.util.ArrayList;
import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The metadata form of the unread results, and the stand-in that says a result was not posted. */
class UnreadResultTest {

    private static final String KEY = "a/001-pods_list";

    @Test
    void theMetadataFormIsPlainMapsAndLeavesAnUnknownRowCountOut() {
        var listed = UnreadResult.toMetadata(List.of(new UnreadResult(KEY, "pods_list", 12, 3),
                new UnreadResult("a/002-logs", "logs", 9, -1)));

        assertEquals(Map.of("key", KEY, "tool", "pods_list", "bytes", 12L, "rows", 3), listed.get(0));
        assertFalse(listed.get(1).containsKey("rows"));
    }

    @Test
    void theMetadataFormIsBounded() {
        var many = new ArrayList<UnreadResult>();
        for (int i = 0; i <= UnreadResult.MAX_ENTRIES; i++) {
            many.add(new UnreadResult(KEY + i, "t", 1, -1));
        }

        assertEquals(UnreadResult.MAX_ENTRIES, UnreadResult.toMetadata(many).size());
    }

    @Test
    void aStandInForAStoredResultSaysWhereItIsAndThatItWasNotPosted() {
        String text = ToolResultStandIn.of("pods_list", "row\n".repeat(100), true, KEY);

        assertTrue(text.contains(KEY), text);
        assertTrue(text.contains("not posted"), text);
        assertFalse(text.contains("posted with your output"), text);
        assertFalse(text.contains("the crew receives all of it"), text);
    }

    @Test
    void aStandInDoesNotDenyAPostingThatHappenedNorClaimOneWithoutAStore() {
        assertFalse(ToolResultStandIn.of("t", "x", true, KEY, true).contains("not posted"));
        String unstored = ToolResultStandIn.of("t", "x", true, null);
        assertFalse(unstored.contains("not posted"), unstored);
        assertFalse(unstored.contains("Stored as"), unstored);
    }
}
