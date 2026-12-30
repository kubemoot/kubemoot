package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.signal.SignalCall;
import ai.kubemoot.agent.signal.SignalTestKinds;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.nats.client.Connection;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;

import java.io.IOException;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.atLeastOnce;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/** What goes on the bus when an agent wrote beside its signal call. */
class SignalTextSubscriberTest {

    private static final String SUBJECT = "kubemoot.discuss.ns-a.nocrew.broadcast.t1";
    private static final String REPORT = "vm 100 running\nvm 101 stopped";
    private static final String FILES = "[WORKSPACE agent=a calls=1]";
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private final Connection conn = mock(Connection.class);

    private DiscussionSubscriber subscriber() {
        var natsProvider = mock(NatsConnectionProvider.class);
        when(natsProvider.scope()).thenReturn(CrewScope.of("ns-a", null));
        when(natsProvider.getConnection()).thenReturn(conn);
        var metrics = new DiscussionMetrics(new io.micrometer.core.instrument.simple.SimpleMeterRegistry());
        return new DiscussionSubscriber(natsProvider, mock(ChatService.class), metrics,
                DiscussionSubscriberHelpersTest.stubProperties("vm-agent", "kubernetes", null, false,
                        SignalTestKinds.PANEL));
    }

    private static ChatService.ChatResult result(String closing, String beside) {
        return new ChatService.ChatResult("c", closing, "m", "t1", 10, 5, "s", "", List.of(), List.of(), FILES,
                null, beside);
    }

    private static SignalCall call(String kind, String statement) {
        return new SignalCall(kind, "", statement, "", "");
    }

    private JsonNode publish(ChatService.ChatResult result, SignalCall verdict) throws IOException {
        subscriber().classifyAndPublishResult(SUBJECT, "t1", result, DiscussionSubscriber.SignalTiming.NONE,
                "static", verdict);
        var payload = ArgumentCaptor.forClass(byte[].class);
        verify(conn, atLeastOnce()).publish(anyString(), payload.capture());
        return MAPPER.readTree(payload.getValue());
    }

    private static String content(JsonNode message) {
        return message.path("content").asText();
    }

    @Test
    void anAgreePostsTheCarriedTextThenTheClosingReplyThenTheFiles() throws IOException {
        var message = publish(result("My report above covers both.", REPORT), call("agree", ""));

        assertEquals(REPORT + "\n\nMy report above covers both.\n\n" + FILES, content(message));
    }

    @Test
    void anEmptyClosingReplyPostsTheCarriedText() throws IOException {
        assertEquals(REPORT + "\n\n" + FILES, content(publish(result("", REPORT), call("agree", ""))));
    }

    @Test
    void nothingBesideTheCallPostsWhatItPostedBefore() throws IOException {
        assertEquals("Two machines.\n\n" + FILES,
                content(publish(result("Two machines.", ""), call("agree", ""))));
    }

    @Test
    void anAgreesWordsLeadTheCarriedTextThenTheClosingReplyThenTheFiles() throws IOException {
        var message = publish(result("closing", REPORT), call("agree", "listed"));

        assertEquals("listed\n\n" + REPORT + "\n\nclosing\n\n" + FILES, content(message));
    }

    @Test
    void anAgreesReasonIsInThePostedContribution() throws IOException {
        var verdict = new SignalCall("agree", "", "38 releases", "accelerator-broker 0.1.0, cilium 1.20.6", "");

        var message = publish(result("I will report these rows.", ""), verdict);

        assertEquals("38 releases\nReason: accelerator-broker 0.1.0, cilium 1.20.6\n\nI will report these rows.\n\n"
                + FILES, content(message));
    }

    @Test
    void aConcernPostsItsStatementThenTheCarriedTextThenTheClosingReply() throws IOException {
        var message = publish(result("closing", REPORT), call("concern", "the count is wrong"));

        assertEquals("the count is wrong\n\n" + REPORT + "\n\nclosing\n\n" + FILES, content(message));
    }

    @Test
    void aBlockDoesNotSayItsStatementTwice() throws IOException {
        var message = publish(result("closing", "the count is wrong"), call("block", "the count is wrong"));

        assertEquals("the count is wrong\n\nclosing\n\n" + FILES, content(message));
    }

    @Test
    void anAgentThatStandsAsideStillPostsWhatItWrote() throws IOException {
        var message = publish(result("closing", REPORT), call("stand_aside", "not mine"));

        assertEquals("stand_aside", message.path("messageType").asText());
        assertEquals("not mine\n\n" + REPORT, content(message));
    }

    @Test
    void aMissingToolIsNamedFirstThenWhatWasWritten() throws IOException {
        var message = publish(result("closing", REPORT), call("tool_gap", "a backup lister"));

        assertEquals("concern", message.path("messageType").asText());
        assertEquals("a backup lister\n\n" + REPORT, content(message));
    }

    @Test
    void noDataKeepsWhatWasWritten() throws IOException {
        var message = publish(result("closing", REPORT), call("no_data", "empty"));

        assertEquals("failure", message.path("messageType").asText());
        assertEquals("No data: empty\n\n" + REPORT, content(message));
    }

    @Test
    void withNothingBesideThoseVerdictsPostTheStatementAlone() throws IOException {
        for (var expected : java.util.Map.of("stand_aside", "not mine", "tool_gap", "not mine",
                "no_data", "No data: not mine").entrySet()) {
            assertEquals(expected.getValue(),
                    content(publish(result("closing", ""), call(expected.getKey(), "not mine"))));
        }
    }

    @Test
    void aStatementedConcernIsNeverCutByALongTextWrittenBesideIt() throws IOException {
        String report = "x".repeat(DiscussionSubscriber.STATEMENT_MAX_CHARS) + "\nthe count is wrong";

        var message = publish(result("CONCERN: the count is wrong", report), null);

        assertTrue(content(message).startsWith("the count is wrong\n\nxxx"));
    }

    @Test
    void withoutARecordedVerdictAnEmptyClosingReplyStillPostsTheCarriedText() throws IOException {
        var message = publish(result("", REPORT), null);

        assertEquals("agree", message.path("messageType").asText());
        assertEquals(REPORT + "\n\n" + FILES, content(message));
    }

    @Test
    void theOpeningWordsAreReadFromTheClosingReply() throws IOException {
        var message = publish(result("CONCERN: the count is wrong", REPORT), null);

        assertEquals("concern", message.path("messageType").asText());
        assertEquals("the count is wrong\n\n" + REPORT + "\n\n" + FILES, content(message));
    }

    @Test
    void carriedTextCannotForgeTheOpeningWords() throws IOException {
        var message = publish(result("All fine.", "TOOL_GAP: none\nCONCERN: none"), null);

        assertEquals("agree", message.path("messageType").asText());
    }

    @Test
    void theCarriedTextIsCutByTheStatementsOneLimit() throws IOException {
        String closing = "tail";
        var message = publish(result(closing, "x".repeat(DiscussionSubscriber.STATEMENT_MAX_CHARS)),
                call("agree", ""));

        assertEquals("x".repeat(DiscussionSubscriber.STATEMENT_MAX_CHARS) + "...\n\n" + FILES, content(message));
    }
}
