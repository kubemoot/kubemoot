package ai.kubemoot.agent.chat;

import java.util.Set;
import java.util.stream.Stream;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.MethodSource;
import org.junit.jupiter.params.provider.ValueSource;

import static org.junit.jupiter.api.Assertions.assertEquals;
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
                CallManifest.HEADER_PREFIX + "agent=a calls=1 errors=0 prefix=a/]",
                "[TOOL CALL conv=9ba55eea-68ca-4c08-8e8f-a40192f6dac1 agent=k8s-helm type=tool_call "
                        + "id=toolu_bdrk_01U3nJc9zqY4Q4XhWmZ8pTqR args={\"action\":\"list\",\"key\":\"k8s-helm/001-helm_list\"}]",
                "[TOOL CALL id=1]",
                "[FOO a=1 b=\"x y\"]",
                "[FOO a='x ] y' b=2 ]",
                "[FOO a={\"k\":[1,2]}]",
                "[FOO a=[\"]\", {\"b\": \"}\"}] c=d]",
                "[FOO A=1]",
                "**[TOOL CALL id=1]**",
                "- `[TOOL CALL id=1]`.",
                "```\n[TOOL CALL id=1]\n```",
                "[FOO a=1]\n[SYNTHESIZE]");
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
                "NOTHING here",
                "[FOO a=1 and more]",
                "[FOO 38 releases a=1]",
                "[FOO a=]",
                "[FOO =1]",
                "[FOO a=\"x]",
                "[FOO a={\"k\":1]",
                "[FOO a=1",
                "[FOO a=\"x\"y]",
                "[FOO a=1] and then some words",
                "[FOO a=1] {\"x\":1}",
                "[FOO a=1](http://x/y)",
                "[Foo a=1]",
                "[F a=1]",
                "The call was [TOOL CALL id=1]",
                "[TOOL CALL id=1]\nEleven pods.",
                "[FOO a={\n}]");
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

    private static final String CALL = "{\"name\": \"signal\", \"arguments\": "
            + "{\"tag\": \"panel-participation\", \"value\": \"NOTED\"}}";

    static Stream<String> toolCallMarkup() {
        return Stream.of(
                "[TOOLCALL 14]\n" + CALL + "\n</tool_call>",
                CALL,
                "  \n" + CALL + "\n  ",
                "<tool_call>\n" + CALL + "\n</tool_call>",
                "<tool_call>" + CALL + "</tool_call>",
                "[TOOLCALL] " + CALL,
                "<|tool_call|>" + CALL + "<|/tool_call|>",
                "```json\n" + CALL + "\n```",
                CALL + "\n" + CALL,
                "<tool_call>\n" + CALL + "\n</tool_call>\n<tool_call>\n" + CALL + "\n</tool_call>",
                "{\"name\": \"lookup\", \"parameters\": {}}",
                "{\"id\": \"1\", \"name\": \"lookup\", \"arguments\": \"{}\"}",
                "{\"type\": \"function\", \"name\": \"lookup\", \"arguments\": {}}",
                "[SYNTHESIZE]\n" + CALL);
    }

    static Stream<String> notToolCallMarkup() {
        return Stream.of(
                "",
                "   ",
                "I would call " + CALL,
                CALL + "\nThere are 11 pods.",
                "Send this:\n```json\n" + CALL + "\n```\nThen wait.",
                "A tool call is written between <tool_call> and </tool_call> tags.",
                "{\"name\": \"web\", \"replicas\": 3}",
                "{\"arguments\": {}}",
                "{\"name\": 3, \"arguments\": {}}",
                "[" + CALL + "]",
                "{\"name\": \"signal\", \"arguments\": {",
                "<tool_call>\n</tool_call>",
                "[SYNTHESIZE]",
                "[TOOLCALL x]\n" + CALL,
                "<|not a token|>" + CALL,
                "<|" + CALL);
    }

    @ParameterizedTest
    @MethodSource("toolCallMarkup")
    void onlyToolCallMarkupIsNoAnswer(String text) {
        assertTrue(ProtocolText.isOnlyToolCallMarkup(text), text);
        assertTrue(ProtocolText.isNoAnswer(text), text);
    }

    @ParameterizedTest
    @MethodSource("notToolCallMarkup")
    void textThatIsNotOnlyRenderingsIsNotToolCallMarkup(String text) {
        assertFalse(ProtocolText.isOnlyToolCallMarkup(text), text);
    }

    private static final String DEFINITION = "{\"name\": \"get_weather\", "
            + "\"description\": \"The weather of a city\", \"parameters\": {\"type\": \"object\"}}";

    static Stream<String> toolDefinitions() {
        return Stream.of(DEFINITION, "```json\n" + DEFINITION + "\n```", CALL + "\n" + DEFINITION);
    }

    @ParameterizedTest
    @MethodSource("toolDefinitions")
    void aToolDefinitionStaysAnAnswer(String text) {
        assertFalse(ProtocolText.isOnlyToolCallMarkup(text), text);
        assertFalse(ProtocolText.isNoAnswer(text), text);
    }

    @Test
    void noTextIsNotToolCallMarkup() {
        assertFalse(ProtocolText.isOnlyToolCallMarkup(null));
    }

    private static final String PROSE = "250 of the cluster's 251 pods have volumes declared in their spec.";
    private static final Set<String> SPEAKERS = Set.of("shell-coordinator");

    private static String afterLeadingProtocol(String text) {
        return text.substring(ProtocolText.endOfLeadingProtocol(text, SPEAKERS));
    }

    @ParameterizedTest
    @ValueSource(strings = {
        "[DECISION from shell-coordinator]\nsignal=AGREE\n",
        "[SYNTHESIZE]\n",
        "\n\n[SYNTHESIZE]\n\n[RESPONSE from a]\n\n",
        "[FOO a=1]\nsignal=AGREE\n",
        "**[DECISION from shell-coordinator]**\nsignal=AGREE\n",
    })
    void leadingProtocolLinesAreCutAway(String lead) {
        assertEquals(PROSE, afterLeadingProtocol(lead + PROSE));
    }

    @ParameterizedTest
    @ValueSource(strings = {
        PROSE,
        "# Volumes\n" + PROSE,
        "  indented\n" + PROSE,
        "[1] " + PROSE,
        "[link](http://example.test)\n" + PROSE,
        "```\n[RESULT]\n```\n" + PROSE,
        "[DONE]\n" + PROSE,
        "[COMMIT]\n" + PROSE,
        "signal=AGREE\n" + PROSE,
        "[DECISION from somebody else]\n" + PROSE,
        "[DECISION from shell-coordinator] we agree\n" + PROSE,
        "[DECISION from shell-coordinator",
        PROSE + "\n[SYNTHESIZE]\nsignal=AGREE\n" + PROSE,
    })
    void textThatDoesNotOpenWithProtocolIsUntouched(String text) {
        assertEquals(text, afterLeadingProtocol(text));
    }

    @Test
    void aPairLineIsCutOnlyWhenItDirectlyFollowsABracketedLine() {
        String later = "signal=AGREE\n" + PROSE;

        assertEquals(later, afterLeadingProtocol("[SYNTHESIZE]\n\n" + later));
        assertEquals("confidence=high\n" + PROSE,
                afterLeadingProtocol("[SYNTHESIZE]\nsignal=AGREE\nconfidence=high\n" + PROSE));
        assertEquals("x=5 pods run\n", afterLeadingProtocol("[SYNTHESIZE]\nx=5 pods run\n"));
    }

    @Test
    void protocolLinesAloneLeaveNothing() {
        assertEquals("", afterLeadingProtocol("[SYNTHESIZE]\nsignal=AGREE"));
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
    void aLongUnclosedPairValueIsScannedOnce() {
        String text = "[FOO a={" + "[".repeat(200_000);

        assertTimeoutPreemptively(java.time.Duration.ofSeconds(5), () -> assertFalse(ProtocolText.isNoAnswer(text)));
    }

    @Test
    void anEmptyResultIsMarkedOnItsCallLine() {
        String manifest = LedgerManifests.of("");

        assertTrue(manifest.contains("bytes=0 "), manifest);
        assertTrue(manifest.contains(CallManifest.EMPTY_RESULT_OPEN), manifest);
    }
}
