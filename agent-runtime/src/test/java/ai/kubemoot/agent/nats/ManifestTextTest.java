package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.CallManifest;
import java.util.Map;
import java.util.Set;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.*;

class ManifestTextTest {

    private static final String K1 = "ns/crew/t1/k8s/001-pods_list";
    private static final String K2 = "ns/crew/t1/k8s/002-events_list";

    private static final String LINE1 = "[CALL key=" + K1 + " tool=pods_list args={\"a\":(1,2)} bytes=9 rows=2 error=false]";
    private static final String LINE2 = "[CALL key=" + K2 + " tool=events_list args={} bytes=5 rows=unknown error=false]";

    private static final String HEADER = "[WORKSPACE agent=k8s calls=2 errors=0 prefix=ns/crew/t1/k8s/]\n";
    private static final String FOOTER = "\nThe results are stored under these keys and are not shown here. Read a key with workspace_query.";
    private static final String MANIFEST = HEADER + LINE1 + "\n" + LINE2 + FOOTER;

    @Test
    void theHeaderAndClosingLineGoAwayAndTheCallLinesStayUnlessAsked() {
        String out = ManifestText.strip("Findings:\n" + MANIFEST, false);

        assertTrue(out.contains(LINE1) && out.contains(LINE2), out);
        assertFalse(out.contains("[WORKSPACE"), out);
        assertFalse(out.contains("not shown here"), out);
    }

    @Test
    void theUserFacingAnswerLosesTheManifestLinesAndKeepsItsOwnText() {
        String answer = "The cluster has 3 pods.\n" + MANIFEST;

        assertEquals("The cluster has 3 pods.\n", ManifestText.strip(answer, true).replaceAll("\\n+$", "\n"));
        assertTrue(ManifestText.strip(answer, false).contains("[CALL key="), "call lines stay unless asked");
        assertEquals("[WORKSPACE no end", ManifestText.strip("[WORKSPACE no end", true));
        assertEquals("The cluster has 3 pods.", DiscussionOrchestrator.publishedContent("synthesis", "The cluster has 3 pods."));
    }

    @Test
    void anEmptyResultBlockGoesWithTheCallLinesAndStaysWhenCallsAreKept() {
        String block = CallManifest.emptyResultText();
        String text = "Own words.\n" + HEADER + LINE2 + "\n" + block + "\n" + LINE1 + FOOTER;

        assertEquals("Own words.\n", ManifestText.strip(text, true).replaceAll("\\n+$", "\n"));
        String kept = ManifestText.strip(text, false);
        assertTrue(kept.contains(block) && kept.contains(LINE2), kept);
        assertFalse(kept.contains("[WORKSPACE"), kept);
    }

    @Test
    void aNonStoringAgentsLinesGoWithTheCallLines() {
        String manifest = ai.kubemoot.agent.chat.LedgerManifests.unstored("pod-a Running", "");
        String text = "Own words.\n" + manifest;

        assertEquals("Own words.\n", ManifestText.strip(text, true).replaceAll("\\n+$", "\n"));
        String kept = ManifestText.strip(text, false);
        assertTrue(kept.contains("[CALL tool=artifact_select"), kept);
        assertFalse(kept.contains("[WORKSPACE"), kept);
    }

    @Test
    void aNotStoredLineGoesWithTheCallLinesFromTheUserFacingAnswer() {
        String answer = "Two pods.\n[WORKSPACE agent=k8s calls=1 errors=0 prefix=]\n"
                + "[NOT STORED tool=pods_list args={} error=false - the result could not be written to the workspace "
                + "and is not available]";

        assertEquals("Two pods.\n\n", ManifestText.strip(answer, true).replaceAll("\\n+$", "\n\n"));
        assertTrue(ManifestText.strip(answer, false).contains("[NOT STORED tool=pods_list"),
                "the synthesizer sees it");
    }

    @Test
    void aPostedResultStaysForTheSynthesizerAndGoesFromTheUserFacingAnswer() {
        String block = "[RESULT]\nNAME  READY\npod-a  1/1\n[END RESULT]";
        String failed = "[FAILED RESULT]\nobject not found\n[END RESULT]";
        String text = "Two pods.\n" + HEADER + LINE1 + "\n" + block + "\n" + LINE2 + "\n" + failed + FOOTER;

        String forSynthesizer = ManifestText.strip(text, false);
        String forUser = ManifestText.strip(text, true);

        assertTrue(forSynthesizer.contains(block) && forSynthesizer.contains(failed), forSynthesizer);
        assertFalse(forUser.contains("pod-a") || forUser.contains("object not found") || forUser.contains("RESULT"),
                forUser);
        assertEquals("Two pods.", forUser.strip());
    }

    @Test
    void anUnclosedResultBlockIsNotMistakenForOne() {
        String text = "Findings\n[RESULT]\nrows that never end";

        assertEquals(text, ManifestText.strip(text, true));
    }

    @Test
    void aTextWithNoManifestIsUnchanged() {
        assertEquals("plain", ManifestText.strip("plain", true));
        assertEquals("", ManifestText.strip("", false));
    }

    private static final String AGENT = "k8s-workloads";
    private static final ThreadLabels.Speakers SPEAKERS =
            new ThreadLabels.Speakers(Set.of(AGENT), Set.of("agree", "triaging"));
    private static final String WORDS = "Twelve pods.";
    private static final String RESPONSE = ThreadLabels.of("agree", AGENT);
    private static final String DRAFT_LABEL = ThreadLabels.of(RatifyText.MSG_DRAFT, AGENT);
    private static final String PREFIX = "ns/crew/t1/k8s/";

    private static String cleaned(String raw) {
        return ManifestText.answer(raw, SPEAKERS);
    }

    private static void assertSurvives(String... texts) {
        for (String text : texts) {
            assertEquals(text, cleaned(text));
        }
    }

    private static void assertRemoved(String... runtimeLines) {
        for (String line : runtimeLines) {
            assertEquals(WORDS, cleaned(line + "\n" + WORDS), line);
        }
    }

    @Test
    void anAuthoredLabelGoesOnlyAtTheStartOfALineAndForAnAgentOfTheThread() {
        assertRemoved(RESPONSE, ThreadLabels.of("failure", AGENT), ThreadLabels.of("triaging", AGENT),
                ThreadLabels.authored(DiscussionOrchestrator.LABEL_FAILURE, AGENT),
                ThreadLabels.earlierFinding(AGENT));
        assertEquals(WORDS, cleaned(RESPONSE + " " + WORDS));
        assertSurvives("DEBUG [RESPONSE from upstream] 200", "[ADVISORY from GitHub] patch now",
                "DEBUG " + RESPONSE + " 200", ThreadLabels.earlierFinding("upstream"),
                RESPONSE + "(http://x) is linked");
    }

    @Test
    void aFixedLabelGoesOnlyAsAWholeLine() {
        assertRemoved(DRAFT_LABEL, PeerAnswerLabel.coordinator());
        assertSurvives("[DRAFT] Quarterly update", "The log says [DRAFT] mid-line", "  " + DRAFT_LABEL,
                PeerAnswerLabel.coordinator() + " said so");
    }

    @Test
    void theClosingLineGoesOnlyAsTheRuntimeWritesItWhole() {
        assertRemoved(CallManifest.footer(PREFIX), CallManifest.footer(""));
        assertSurvives("The results are stored under these keys: a, b",
                "Note: " + CallManifest.footer(PREFIX), CallManifest.footer(PREFIX) + " And more.");
    }

    @Test
    void aDelimiterGoesOnlyAsAWholeLine() {
        assertRemoved(StoredResults.CLOSE, SourcedClaims.CHECKED_OPEN);
        assertSurvives("the marker " + StoredResults.CLOSE + " ends a block");
    }

    @Test
    void nothingInAFencedCodeBlockIsRemoved() {
        String quoted = String.join("\n", RESPONSE, DRAFT_LABEL, LINE1, CallManifest.emptyResultText(),
                CallManifest.footer(PREFIX));
        for (String fenced : new String[] {"```\n" + quoted + "\n```", "~~~~ text\n" + quoted + "\n~~~~",
                "  ```\n" + quoted + "\n  ```", "```\n" + quoted}) {
            assertEquals(fenced, cleaned(fenced));
            assertEquals(fenced, cleaned(RESPONSE + "\n" + fenced));
        }
        String closed = "```\ncode\n```";
        assertEquals(closed + "\n" + WORDS, cleaned(closed + "\n" + RESPONSE + "\n" + WORDS));
    }

    @Test
    void aResultBlockWhoseDataOpensAFenceIsStillRemovedWithWhatFollows() {
        String block = CallManifest.RESULT_OPEN + "\n```\n" + CallManifest.RESULT_CLOSE;

        assertEquals(WORDS, cleaned(block + "\n" + RESPONSE + "\n" + WORDS));
    }

    @Test
    void anAnswerNothingWasRemovedFromIsDeliveredAsItIs() {
        assertSurvives("-", "N/A", "\u2705", "...", "  Twelve.\n", "[ERROR] disk full", "[CALL] and [RESULT]");
    }

    @Test
    void nothingLeftAfterRemovalIsAnEmptyAnswer() {
        for (String raw : new String[] {null, "", " \n ", RESPONSE, DRAFT_LABEL + "\n-\n", RESPONSE + " ..."}) {
            assertEquals("", cleaned(raw), String.valueOf(raw));
        }
    }

    @Test
    void aVeryLongAnswerIsCleanedWhole() {
        String body = "Pod is Running. ".repeat(20_000);

        assertEquals(body.strip(), cleaned(RESPONSE + " " + body));
        String unclosed = "[".repeat(100_000) + "x";
        assertEquals(unclosed, cleaned(unclosed));
    }

    @Test
    void anInlineFenceMarkerOpensNoBlock() {
        for (String inline : new String[] {"```x```", "~~~x~~~", "``` a `b`"}) {
            assertEquals(inline + "\n" + WORDS, cleaned(inline + "\n" + RESPONSE + "\n" + WORDS), inline);
        }
    }

    @Test
    void theFactsCheckKeepsFixedLabelsAndDelimitersAsText() {
        String text = DRAFT_LABEL + "\n" + StoredResults.CLOSE;

        assertEquals(text, ManifestText.strip(text, true));
        assertEquals(text, DiscussionFacts.ownText(text));
        assertEquals("", ManifestText.forReader(text, SPEAKERS));
    }

    @Test
    void labelsStayInTheSynthesizersView() {
        String thread = RESPONSE + "\nfound";

        assertEquals(thread, ManifestText.strip(thread, false));
    }

    @Test
    void callNumbersAreReadFromKeysOfTheSameAgentOnly() {
        String prefix = "ns/crew/t1/k8s/";
        for (var e : Map.of(K1, 1, "ns/crew/t1/k8s/017-x", 17, "ns/crew/t1/k8s/agree-uuid", 0,
                "ns/crew/t1/k8s/sub/003-x", 0, "ns/crew/t1/k8s/-x", 0).entrySet()) {
            assertEquals(e.getValue(), DiscussionArtifacts.callNumberOf(e.getKey(), prefix), e.getKey());
        }
    }

    @Test
    void theNoCallLineStaysForTheSynthesisAndGoesFromTheUserFacingAnswer() {
        String line = CallManifest.noCallLine("compute", 8);
        String text = "There are 12 pods.\n\n" + line;

        assertTrue(ManifestText.strip(text, false).contains(line), "the synthesis sees what the finding rests on");
        assertEquals("There are 12 pods.", ManifestText.strip(text, true).strip());
    }
}
