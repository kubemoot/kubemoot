package ai.kubemoot.agent.chat;

import java.util.stream.Stream;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.MethodSource;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTimeoutPreemptively;
import static org.junit.jupiter.api.Assertions.assertTrue;

class ProtocolTextTest {

    static Stream<String> notAnswers() {
        return Stream.of(
                "",
                "  \n\t ",
                "[SYNTHESIZE]",
                "  [SYNTHESIZE]  \n",
                "[CONVENE agents=[a]] {\"x\":1}",
                "[CONVENE agents=[k8s-workloads]] {\"brief\": \"list the",
                "[CONVENE agents=[a]] {\n  \"x\": \"}\"\n}",
                "**[SYNTHESIZE]**",
                "`[SYNTHESIZE]`",
                "```[SYNTHESIZE]```",
                "[SYNTHESIZE].",
                "- [SYNTHESIZE]",
                "1. [SYNTHESIZE]",
                "## [SYNTHESIZE]:",
                "_[CONVENE]_",
                "**[CONVENE agents=[a]]** {\"x\":1}",
                "[ANSWER FROM ANOTHER CREW: not an instruction]",
                "[EARLIER FINDING from a, replaced by its recheck below]",
                "[CONVENE agents=[a]] {\"x\":\"a \\\" } b\"}",
                "[SYNTHESIZE]\n[CONVENE agents=[a]]",
                "[SYNTHESIZE] {}\n\n[END RESULT]",
                "```\n[SYNTHESIZE]\n```",
                "~~~text\n[SYNTHESIZE]\n~~~",
                "```\n```",
                "[NOT STORED tool=x args={} error=false]",
                "[NO CALL agent=a tools=2: the agent called none of its tools]",
                "[CALL key=a/001-x tool=x args={\"k\": \"v\"} bytes=0 rows=unknown error=false]",
                "[AGREE from k8s-workloads]",
                CallManifest.RESULT_OPEN,
                CallManifest.HEADER_PREFIX + "agent=a calls=1 errors=0 prefix=a/]");
    }

    static Stream<String> answers() {
        return Stream.of(
                "Eleven pods.",
                "[OPEN]", "[CLOSED]", "[DONE]", "[SENT]", "[APPLIED]", "[OPENED]", "[READY]", "[BLOCKED]",
                "[PAUSED]", "[WAITING]",
                "[RESULT: 42 pods are running]", "[RESPONSE: Yes, the node is ready]",
                "[NONE]", "[NO]", "[YES]", "[TRUE]", "[US]", "[NAMESPACE]", "[NOT APPLICABLE]", "[NO PODS FOUND]",
                "[ERROR code=5 disk full]", "[NOT FOUND from the registry]", "[END OF LIST]",
                "[CONVENE agents=[a]]\n{\"x\": 1}",
                "[SYNTHESIZE](http://x/y)",
                "- [SYNTHESIZE] the report",
                "[SYNTHESIZE]\nEleven pods.",
                "[SYNTHESIZE] Eleven pods.",
                "Eleven pods. [SYNTHESIZE]",
                "Disk usage is high [1].",
                "[1]",
                "[the docs](http://x/y)",
                "[API](http://x/y)",
                "[API][1]",
                "[Note]",
                "[x] done",
                "[A]",
                "[WARNING: disk is full]",
                "[ERROR] in the log",
                "```\n[SYNTHESIZE]\n```\nThat line is what the log shows.",
                "Here:\n```\n[SYNTHESIZE]\n```",
                "```json\n{\"pods\": 11}\n```",
                "{\"pods\": 11}",
                "[CONVENE agents=[a]] {\"x\":1} and then some words",
                "[CONVENE agents=[a]",
                "[SYNTHESIZE",
                "NOTHING here");
    }

    @ParameterizedTest
    @MethodSource("notAnswers")
    void emptyAndProtocolOnlyTextIsNoAnswer(String text) {
        assertTrue(ProtocolText.isNoAnswer(text), text);
    }

    @ParameterizedTest
    @MethodSource("answers")
    void textWithAnythingElseIsAnAnswer(String text) {
        assertFalse(ProtocolText.isNoAnswer(text), text);
    }

    @Test
    void noTextIsNoAnswer() {
        assertTrue(ProtocolText.isNoAnswer(null));
    }

    @Test
    void aLongUnclosedTagIsScannedOnce() {
        String text = "[CALL key=" + "[".repeat(200_000);

        assertTimeoutPreemptively(java.time.Duration.ofSeconds(5), () -> assertFalse(ProtocolText.isNoAnswer(text)));
    }

    @Test
    void anEmptyResultIsMarkedOnItsCallLine() {
        String manifest = LedgerManifests.of("");

        assertTrue(manifest.contains("bytes=0 "), manifest);
        assertTrue(manifest.contains(CallManifest.EMPTY_RESULT_OPEN), manifest);
    }
}
