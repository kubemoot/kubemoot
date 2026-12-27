package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.CallManifest;
import java.util.Map;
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

    @Test
    void nothingUsableIsAnEmptyAnswer() {
        for (String raw : new String[] {null, "", " \n ", "...", "[SYNTHESIS]", "[RESPONSE from a]\n---\n"}) {
            assertEquals("", ManifestText.answer(raw), String.valueOf(raw));
        }
    }

    @Test
    void anAnswerWithoutRuntimeLinesIsReturnedAsItIs() {
        for (String text : new String[] {"  Twelve.\n", "[ERROR] disk full", "[RESPONSE from API](http://x)",
                "[DRAFT](notes.md) is linked", "The log says [DRAFT] mid-line", "[CALL] and [RESULT]"}) {
            assertEquals(text, ManifestText.answer(text));
        }
    }

    @Test
    void aVeryLongAnswerIsCleanedWhole() {
        String body = "Pod is Running. ".repeat(20_000);

        assertEquals(body.strip(), ManifestText.answer("[RESPONSE from a] " + body));
        String unclosed = "[".repeat(100_000) + "x";
        assertEquals(unclosed, ManifestText.answer(unclosed));
    }

    @Test
    void labelsStayInTheSynthesizersView() {
        String thread = ThreadLabels.of("agree", "k8s") + "\nfound";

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
