package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.UnreadResult;
import ai.kubemoot.agent.prompt.PromptFiles;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Instant;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.function.Supplier;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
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
        var message = new DiscussionOrchestrator.MessageRecord(agent, "agree", "found", "general", Instant.EPOCH,
                false, null, unread);
        return replaced ? message.asReplaced() : message;
    }

    private static ThreadCatalog.Entry stored(String agent, String name, String tool, long bytes) {
        return new ThreadCatalog.Entry(PREFIX + agent + "/" + name, agent, tool, "{\"call\":\"" + name + "\"}", -1, bytes,
                "text/plain", false);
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
        assertTrue(view.contains("Not shown:"), view);
    }

    @Test
    void aResultOpenedWithNothingReportedIsListedAsSuchAndNotAsNotRead() {
        var messages = List.of(message("k8s", false, "k8s/001-pods_list", "k8s/002-pods_list"));
        var held = source(new AtomicInteger(), stored("k8s", "001-pods_list", "pods_list", 100),
                stored("k8s", "002-pods_list", "pods_list", 7));

        String partly = UnreadResults.view(messages, held, Set.of(), Set.of(), Set.of("k8s/001-pods_list"));
        assertTrue(partly.contains("Not shown: from k8s, tool pods_list, stored results: 1, 7 bytes"), partly);
        assertTrue(partly.contains("Opened, nothing reported: from k8s, tool pods_list, stored results: 1, 100 bytes"),
                partly);
        String all = UnreadResults.view(messages, held, Set.of(), Set.of(), Set.of("k8s/*-pods_list"));
        assertFalse(all.contains("Not shown:"), all);
        assertTrue(all.contains("stored results: 2, 107 bytes"), all);
        assertEquals("", UnreadResults.view(messages, held, Set.of(), Set.of("k8s/*-pods_list"),
                Set.of("k8s/001-pods_list")), "a reported read wins");
    }

    @Test
    void aCopiedLineOfEitherKindIsRecognised() {
        String opened = "- Opened, nothing reported: from k8s, tool pods_list, stored results: 1, 9 bytes in all.";

        assertTrue(UnreadResults.line().matcher(opened).find());
        assertFalse(UnreadResults.line().matcher(opened + " and more").find());
    }

    @Test
    void aReadRemovesOnlyTheResultsItNamesFromTheirGroup() {
        var messages = List.of(message("k8s", false, "k8s/001-pods_list", "k8s/002-pods_list", "k8s/003-pods_list"));
        var held = source(new AtomicInteger(), stored("k8s", "001-pods_list", "pods_list", 100),
                stored("k8s", "002-pods_list", "pods_list", 50), stored("k8s", "003-pods_list", "pods_list", 7));

        var partly = UnreadResults.unread(messages, held, Set.of(), Set.of("k8s/001-pods_list"));

        assertEquals(1, partly.size());
        assertEquals(2, partly.get(0).count());
        assertEquals(57, partly.get(0).bytes());
        assertEquals(List.of("k8s/002-pods_list", "k8s/003-pods_list"), partly.get(0).keys());
        String view = UnreadResults.view(messages, held, Set.of(), Set.of(PREFIX + "k8s/001-pods_list"));
        assertTrue(view.contains("stored results: 2, 57 bytes"), view);
        assertEquals("", UnreadResults.view(messages, held, Set.of(), Set.of("k8s/*-pods_list")));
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
    void theStoreIsNotReadWhenNothingIsListed() {
        var reads = new AtomicInteger();

        assertEquals("", UnreadResults.view(List.of(message("k8s", false)), source(reads), Set.of()));
        assertEquals(0, reads.get());
    }

    @Test
    void aReplacedContributionStillCountsItsUnreadResults() {
        var messages = List.of(message("k8s", true, "k8s/001-pods_list"), message("k8s", false));

        String view = UnreadResults.view(messages,
                source(new AtomicInteger(), stored("k8s", "001-pods_list", "pods_list", 100)), Set.of());

        assertTrue(view.contains("stored results: 1, 100 bytes"), view);
    }

    private static ThreadCatalog.Entry withArgs(String name, String args) {
        return new ThreadCatalog.Entry(PREFIX + "k8s/" + name, "k8s", "pods_list", args, -1, 100, "text/plain",
                false);
    }

    @Test
    void aRechecksCopyOfTheSameCallCountsOnceAndAnotherCallCountsAgain() {
        var messages = List.of(message("k8s", true, "k8s/001-pods_list"),
                message("k8s", false, "k8s/002-pods_list", "k8s/003-pods_list"));
        var held = source(new AtomicInteger(), withArgs("001-pods_list", "{}"), withArgs("002-pods_list", "{}"),
                withArgs("003-pods_list", "{\"namespace\":\"a\"}"));

        assertTrue(UnreadResults.view(messages, held, Set.of()).contains("stored results: 2, 200 bytes"));
        assertTrue(UnreadResults.view(messages, held, Set.of("k8s/002-pods_list"))
                .contains("stored results: 1, 100 bytes"), "a copy shown whole reads the original too");
    }

    @Test
    void callsWhoseArgumentsWereCutAreNotTakenForOneAnother() {
        String cut = "{\"q\":\"x" + ai.kubemoot.agent.chat.TextCut.MARKER;
        var held = source(new AtomicInteger(), withArgs("001-pods_list", cut), withArgs("002-pods_list", cut));

        String view = UnreadResults.view(List.of(message("k8s", false, "k8s/001-pods_list", "k8s/002-pods_list")),
                held, Set.of());

        assertTrue(view.contains("stored results: 2, 200 bytes"), view);
    }

    @Test
    void anAnswerDoesNotCarryACopiedUnreadLine() {
        String view = UnreadResults.view(List.of(message("k8s", false, "k8s/001-pods_list")),
                source(new AtomicInteger(), stored("k8s", "001-pods_list", "pods_list", 100)), Set.of());
        var speakers = new ThreadLabels.Speakers(Set.of(), Set.of());

        String answer = ManifestText.answer("Two pods restart.\n- " + view.strip() + "\nThe pod list was not read.",
                speakers);

        assertEquals("Two pods restart.\nThe pod list was not read.", answer);
    }

    @Test
    void anAnswerKeepsOrdinaryTextAndAFencedCopy() {
        var speakers = new ThreadLabels.Speakers(Set.of(), Set.of());
        String ordinary = "Not shown: the pod list, which was too large.";
        String fenced = "The format is:\n```\nNot shown: from a, tool b, stored results: 1, 2 bytes in all.\n```";

        assertEquals(ordinary, ManifestText.answer(ordinary, speakers));
        assertEquals(fenced, ManifestText.answer(fenced, speakers));
    }

    @Test
    void anUnreadLineWithTextAfterItIsKeptAndTheBareLineIsNot() {
        var speakers = new ThreadLabels.Speakers(Set.of(), Set.of());
        String line = "Not shown: from a, tool b, stored results: 1, 2 bytes in all.";
        String continued = line + " The pod list is therefore unknown.";

        assertEquals(continued, ManifestText.answer(continued, speakers));
        assertEquals("Done.", ManifestText.answer("Done.\n**" + line + "**", speakers));
    }

    @Test
    void aSectionWithNoWordsOfItsOwnStripsNothing(@TempDir Path dir) throws IOException {
        try {
            for (String section : List.of("", "${agent} ${tool}: ${count}, ${bytes}.")) {
                Files.writeString(dir.resolve("context-blocks.md"), "<!-- section: unread-group -->\n" + section
                        + "\n<!-- section: unreported-group -->\n" + section);
                PromptFiles.useDirectory(dir);

                assertFalse(UnreadResults.line().matcher("Two pods restart.\n\n- one: 1, 2.").find(), section);
            }
        } finally {
            PromptFiles.useDirectory(null);
        }
    }

    @Test
    void theFileRulesApplyToAThreadThatHoldsOnlyUnreadLines() {
        String view = UnreadResults.view(List.of(message("k8s", false, "k8s/001-pods_list")),
                source(new AtomicInteger(), stored("k8s", "001-pods_list", "pods_list", 100)), Set.of());

        assertTrue(SynthesisFiles.rulesFor("a stand-aside" + view).contains("not shown is not evidence"));
        assertEquals("", SynthesisFiles.rulesFor("a stand-aside"));
    }

    @Test
    void aValueFromAMessageIsBoundedAndCannotBreakALogLine() {
        assertEquals("a??b?", UnreadResults.forLog("a\r\nb\u2028"));
        assertEquals("", UnreadResults.forLog(null));
        assertTrue(UnreadResults.forLog("x".repeat(10_000)).length() < 2 * UnreadResult.MAX_KEY_CHARS);
    }

    @Test
    void thePatternForAViewWithNoWordsMatchesNothing() {
        for (String text : List.of("", " ", "a", "a b", "line one\nline two")) {
            assertFalse(UnreadResults.NOTHING.matcher(text).find(), text);
        }
    }
}
