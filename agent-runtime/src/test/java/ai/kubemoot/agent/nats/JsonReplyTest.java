package ai.kubemoot.agent.nats;

import static org.junit.jupiter.api.Assertions.assertEquals;

import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.ValueSource;

class JsonReplyTest {

    private static final String OBJECT = "{\"readings\": []}";

    @Test
    void anObjectAloneOrInAFenceIsReturned() {
        assertEquals(OBJECT, JsonReply.body(OBJECT));
        assertEquals(OBJECT, JsonReply.body("```json\n" + OBJECT + "\n```"));
        assertEquals("[1]", JsonReply.body("[1]"));
    }

    @Test
    void proseBeforeTheObjectIsLeftOut() {
        assertEquals(OBJECT, JsonReply.body("The pods must be read.\n" + OBJECT));
        assertEquals(OBJECT + " as asked", JsonReply.body("The {reader} is compute: " + OBJECT + " as asked"));
    }

    @Test
    void theLastObjectIsTheAnswerWhateverExampleTheProseHolds() {
        assertEquals(OBJECT, JsonReply.body("Not {} and not {\"readings\": [1]}. Mine:\n" + OBJECT));
        assertEquals("{\"a\": {\"b\": 1}}", JsonReply.body("Mine: {\"a\": {\"b\": 1}}"));
    }

    @Test
    void aReplyThatOpensWithABraceIsTakenAsItIs() {
        String two = OBJECT + " then {\"a\": 1}";
        assertEquals(two, JsonReply.body(two));
    }

    @ParameterizedTest
    @ValueSource(strings = {"Here: {\"selected\":[\"a\"],\"tasks\":{\"a\":\"x\"}",
            "Here: {selected: [\"a\"], \"tasks\": {\"a\":\"x\"}}",
            "Here: {} and {\"selected\":[\"a\"],\"tasks\":{\"a\":\"x\"}"})
    void aBrokenObjectNeverGivesUpAnObjectInsideIt(String reply) {
        assertEquals(reply, JsonReply.body(reply));
    }

    @ParameterizedTest
    @ValueSource(strings = {"", "The pods must be read.", "The set {a, b} holds {", "I would read it { \"readings\": ["})
    void aReplyWithNoWholeObjectIsReturnedAsItIs(String reply) {
        assertEquals(reply, JsonReply.body(reply));
    }

    @Test
    void noReplyIsEmptyAndTheSearchIsBounded() {
        assertEquals("", JsonReply.body(null));
        String braces = "x" + "{".repeat(JsonReply.MAX_STARTS) + OBJECT;
        assertEquals(braces, JsonReply.body(braces));
    }
}
