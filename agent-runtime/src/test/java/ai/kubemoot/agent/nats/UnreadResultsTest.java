package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.UnreadResult;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.time.Instant;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.function.Supplier;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** What the coordinator accepts of a signal's unread results, and the lines it is shown. */
class UnreadResultsTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String PREFIX = "ns/crew/t1/";

    private static JsonNode signal(Object listed) {
        return MAPPER.valueToTree(Map.of("metadata", Map.of(UnreadResult.METADATA_KEY, listed)));
    }

    private static Map<String, Object> entry(Object key, Object tool, Object bytes) {
        return Map.of("key", key, "tool", tool, "bytes", bytes);
    }

    @Test
    void whatASignalListsSurvivesTheRoundTrip() {
        var unread = List.of(new UnreadResult("k8s/001-pods_list", "pods_list", 42, 7),
                new UnreadResult("k8s/002-logs", "logs", 9, -1));

        assertEquals(unread, UnreadResults.received(signal(UnreadResult.toMetadata(unread)), "k8s"));
    }

    @Test
    void aMissingNullOrMisshapenFieldListsNothing() throws Exception {
        assertEquals(List.of(), UnreadResults.received(MAPPER.readTree("{}"), "k8s"));
        assertEquals(List.of(), UnreadResults.received(MAPPER.readTree("{\"metadata\":{}}"), "k8s"));
        assertEquals(List.of(),
                UnreadResults.received(MAPPER.readTree("{\"metadata\":{\"unreadResults\":null}}"), "k8s"));
        assertEquals(List.of(), UnreadResults.received(signal("k8s/001-pods_list"), "k8s"));
        assertEquals(List.of(), UnreadResults.received(signal(List.of("text", 3)), "k8s"));
        assertEquals(List.of(), UnreadResults.received(signal(List.of(entry("k8s/001-a", "a", 1))), ""));
    }

    @Test
    void malformedOverlongAndForgedEntriesAreDropped() {
        var bad = List.of(
                entry("other/001-pods_list", "pods_list", 1),
                entry("ns/crew/t2/k8s/001-pods_list", "pods_list", 1),
                entry("k8s/../other/001-pods_list", "pods_list", 1),
                entry("k8s/", "pods_list", 1),
                entry("k8s/" + "x".repeat(UnreadResult.MAX_KEY_CHARS), "pods_list", 1),
                entry("k8s/001-a", "x".repeat(UnreadResult.MAX_TOOL_CHARS + 1), 1),
                entry("k8s/001-a", "", 1),
                entry("k8s/001-a", "a", -1),
                entry("k8s/001-a", "a", "many"),
                entry(5, "a", 1),
                entry("k8s/009-good", "good", 1));

        assertEquals(List.of(new UnreadResult("k8s/009-good", "good", 1, -1)),
                UnreadResults.received(signal(bad), "k8s"));
    }

    @Test
    void aListOverTheBoundIsCut() {
        var many = new ArrayList<Map<String, Object>>();
        for (int i = 0; i < UnreadResult.MAX_ENTRIES + 5; i++) {
            many.add(entry("k8s/" + i + "-a", "a", 1));
        }

        assertEquals(UnreadResult.MAX_ENTRIES, UnreadResults.received(signal(many), "k8s").size());
    }

    private static DiscussionOrchestrator.MessageRecord message(String agent, boolean replaced, String... keys) {
        var unread = new ArrayList<UnreadResult>();
        for (String key : keys) {
            unread.add(new UnreadResult(key, "claimed", 1, -1));
        }
        var record = new DiscussionOrchestrator.MessageRecord(agent, "agree", "found", "general", Instant.EPOCH,
                false, null, unread);
        return replaced ? record.asReplaced() : record;
    }

    private static ThreadCatalog.Entry stored(String agent, String name, String tool, long bytes) {
        return new ThreadCatalog.Entry(PREFIX + agent + "/" + name, agent, tool, "{}", -1, bytes, "text/plain", false);
    }

    private static Supplier<StoredResults.Source> source(AtomicInteger reads, ThreadCatalog.Entry... calls) {
        return () -> {
            reads.incrementAndGet();
            return new StoredResults.Source(PREFIX, List.of(calls), (call, max) -> null, 0, 0, 0, () -> false);
        };
    }

    @Test
    void unreadResultsAreGroupedByProducerAndToolWithTheStoredSizes() {
        var messages = List.of(message("k8s", false, "k8s/001-pods_list", "k8s/002-pods_list", "k8s/003-events"),
                message("gpu", false, "gpu/001-pods_list"));

        String view = UnreadResults.view(messages, source(new AtomicInteger(),
                stored("k8s", "001-pods_list", "pods_list", 100), stored("k8s", "002-pods_list", "pods_list", 50),
                stored("k8s", "003-events", "events", 7), stored("gpu", "001-pods_list", "pods_list", 3)), Set.of());

        assertTrue(view.contains("from k8s, tool pods_list, stored results: 2, 150 bytes"), view);
        assertTrue(view.contains("from k8s, tool events, stored results: 1, 7 bytes"), view);
        assertTrue(view.contains("from gpu, tool pods_list, stored results: 1, 3 bytes"), view);
        assertTrue(view.contains("nobody has read"), view);
    }

    @Test
    void aKeyTheStoreDoesNotHoldAndAResultShownWholeAreLeftOut() {
        var messages = List.of(message("k8s", false, "k8s/001-pods_list", "k8s/404-gone"));
        var held = source(new AtomicInteger(), stored("k8s", "001-pods_list", "pods_list", 100));

        String view = UnreadResults.view(messages, held, Set.of());

        assertTrue(view.contains("stored results: 1, 100 bytes"), view);
        assertEquals("", UnreadResults.view(messages, held, Set.of("k8s/001-pods_list")));
    }

    @Test
    void theStoreIsNotReadWhenNothingIsListedOrTheListingWasReplaced() {
        var reads = new AtomicInteger();

        assertEquals("", UnreadResults.view(List.of(message("k8s", false), message("gpu", true, "gpu/001-a")),
                source(reads), Set.of()));
        assertEquals(0, reads.get());
    }
}
