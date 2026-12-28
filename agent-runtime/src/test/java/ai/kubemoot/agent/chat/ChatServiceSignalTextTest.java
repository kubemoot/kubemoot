package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.mcp.McpClientService;
import ai.kubemoot.agent.memory.CrewMemory;
import ai.kubemoot.agent.nats.AgentHeartbeatService;
import ai.kubemoot.agent.nats.DiscussionOrchestrator;
import ai.kubemoot.agent.rag.RagClient;
import ai.kubemoot.agent.signal.SignalScope;
import ai.kubemoot.agent.signal.SignalTestKinds;
import com.fasterxml.jackson.databind.ObjectMapper;
import dev.langchain4j.agent.tool.ToolExecutionRequest;
import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.data.message.AiMessage;
import dev.langchain4j.data.message.ChatMessage;
import dev.langchain4j.data.message.UserMessage;
import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.response.ChatResponse;
import dev.langchain4j.model.output.FinishReason;
import dev.langchain4j.model.output.TokenUsage;
import dev.langchain4j.service.tool.ToolExecutor;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.spy;
import static org.mockito.Mockito.when;

/** The tool loop keeps what an agent wrote beside its signal call, for its contribution. */
class ChatServiceSignalTextTest {

    private static final String REPORT = "vm 100 running\nvm 101 stopped";
    private static final String AGREE = "{\"kind\":\"agree\",\"statement\":\"listed\"}";
    private static final String DATA = "{\"items\":[\"rig0\"]}";

    private ChatModel chatModel;
    private McpClientService mcpClient;

    @BeforeEach
    void setUp() {
        chatModel = mock(ChatModel.class);
        mcpClient = mock(McpClientService.class);
        var executor = mock(ToolExecutor.class);
        when(executor.execute(any(), any())).thenReturn(DATA);
        var tools = new LinkedHashMap<ToolSpecification, ToolExecutor>();
        tools.put(ToolSpecification.builder().name("list").description("list").build(), executor);
        when(mcpClient.getToolSpecifications()).thenReturn(tools);
    }

    private ChatService service(String role, int iterations, CrewMemory memory) {
        return new ChatService(chatModel, mock(RagClient.class), mcpClient, mock(DiscussionOrchestrator.class),
                ChatServiceToolLoopTest.stubProperties(iterations, role),
                mock(AgentHeartbeatService.class), new ObjectMapper(),
                null, null, memory, null, null, null, null, null, null);
    }

    private static ToolExecutionRequest call(String name, String arguments) {
        return ToolExecutionRequest.builder().id("c-" + name).name(name).arguments(arguments).build();
    }

    private static AiMessage signal(String text) {
        var request = call("signal", AGREE);
        return text == null ? AiMessage.from(List.of(request)) : AiMessage.from(text, List.of(request));
    }

    private static AiMessage lists(String text) {
        var request = call("list", "{}");
        return text == null ? AiMessage.from(List.of(request)) : AiMessage.from(text, List.of(request));
    }

    private static ChatResponse reply(AiMessage message, FinishReason finish) {
        return ChatResponse.builder().aiMessage(message).finishReason(finish)
                .tokenUsage(new TokenUsage(100, 20)).build();
    }

    private AtomicInteger says(ChatResponse... turns) {
        var turn = new AtomicInteger();
        when(chatModel.chat(any(ChatRequest.class)))
                .thenAnswer(inv -> turns[Math.min(turn.getAndIncrement(), turns.length - 1)]);
        return turn;
    }

    private AtomicInteger says(AiMessage... turns) {
        return says(java.util.Arrays.stream(turns).map(m -> reply(m, FinishReason.STOP))
                .toArray(ChatResponse[]::new));
    }

    private static List<ChatMessage> question() {
        return new ArrayList<>(List.of(UserMessage.from("which vms?")));
    }

    private ChatService.ToolLoopResult loop(String role, int iterations, ToolCallLedger ledger) {
        try (var scope = SignalScope.bind(SignalTestKinds.panel())) {
            return service(role, iterations, null).callWithToolLoop(question(), chatModel, "s", "test",
                    "tooler".equals(role), 0, ledger);
        }
    }

    private static ToolCallLedger ledger() {
        return ToolCallLedger.forLoop(new ChatServiceCallFilesTest.FakeStore(), "th", "agent-x",
                java.util.OptionalLong.empty());
    }

    @Test
    void theTextBesideTheSignalIsKeptApartFromTheClosingReply() {
        says(signal(REPORT), new AiMessage("My report above covers both."));

        var result = loop("analyst", 8, null);

        assertEquals(REPORT, result.beside());
        assertEquals("My report above covers both.", result.text());
    }

    @Test
    void textBesideAnotherToolCallIsNotCarried() {
        says(lists("Let me look."), signal(null), new AiMessage("Two machines."));

        var result = loop("analyst", 8, null);

        assertEquals("", result.beside());
        assertEquals("Two machines.", result.text());
    }

    @Test
    void textBesideASignalAndAnotherCallInOneReplyIsCarried() {
        var both = AiMessage.from(REPORT, List.of(call("list", "{}"), call("signal", AGREE)));
        says(both, new AiMessage("done"));

        assertEquals(REPORT, loop("analyst", 8, null).beside());
    }

    @Test
    void severalSignalCallsCarryTheirTextsInOrderAndTheLastDecides() {
        var concern = AiMessage.from("second look", List.of(
                call("signal", "{\"kind\":\"concern\",\"statement\":\"doubt\"}")));
        says(signal("first look"), concern, new AiMessage("closing"));

        try (var scope = SignalScope.bind(SignalTestKinds.panel())) {
            var result = service("analyst", 8, null).callWithToolLoop(question(), chatModel, "s", "test", false, 0);

            assertEquals("first look\n\nsecond look", result.beside());
            assertEquals("concern", scope.call().orElseThrow().kind());
        }
    }

    @Test
    void outsideADiscussionTurnNothingIsCarried() {
        says(signal(REPORT), new AiMessage("done"));

        var result = service("analyst", 8, null).callWithToolLoop(question(), chatModel, "s", "test", false, 0);

        assertEquals("", result.beside());
    }

    @Test
    void anEmptyClosingReplyIsNotRetriedWhenTheFindingWasWritten() {
        var turns = says(signal(REPORT), new AiMessage(""));

        var result = loop("analyst", 8, null);

        assertEquals(REPORT, result.beside());
        assertEquals("", result.text());
        assertEquals(2, turns.get());
    }

    @Test
    void anEmptyClosingReplyWithNothingBesideIsStillRetried() {
        var turns = says(signal(null), new AiMessage(""), new AiMessage("late answer"));

        assertEquals("late answer", loop("analyst", 8, null).text());
        assertEquals(3, turns.get());
    }

    @Test
    void anEchoOfTheInstructionsBesideTheCallIsNotCarried() {
        String instruction = "Always report every machine you were asked about.";
        var properties = spy(ChatServiceToolLoopTest.stubProperties(8, "analyst"));
        when(properties.systemPrompt()).thenReturn(java.util.Optional.of(instruction));
        var chat = new ChatService(chatModel, mock(RagClient.class), mcpClient, mock(DiscussionOrchestrator.class),
                properties, mock(AgentHeartbeatService.class), new ObjectMapper(),
                null, null, null, null, null, null, null, null, null);
        says(signal(instruction), new AiMessage("done"));

        try (var scope = SignalScope.bind(SignalTestKinds.panel())) {
            assertEquals("", chat.callWithToolLoop(question(), chatModel, "s", "test", false, 0).beside());
        }
    }

    @Test
    void aReportThatQuotesItsInstructionsHeavilyIsStillCarried() {
        String instructions = "Always report every machine you were asked about.\nState the source of each value.";
        var properties = spy(ChatServiceToolLoopTest.stubProperties(8, "analyst"));
        when(properties.systemPrompt()).thenReturn(java.util.Optional.of(instructions));
        var chat = new ChatService(chatModel, mock(RagClient.class), mcpClient, mock(DiscussionOrchestrator.class),
                properties, mock(AgentHeartbeatService.class), new ObjectMapper(),
                null, null, null, null, null, null, null, null, null);
        String report = "Always report every machine you were asked about.\nvm 100 running";
        says(signal(report), new AiMessage("done"));

        try (var scope = SignalScope.bind(SignalTestKinds.panel())) {
            assertEquals(report, chat.callWithToolLoop(question(), chatModel, "s", "test", false, 0).beside());
        }
    }

    @Test
    void theClosingReportIsNeverCutAwayByALongTextWrittenEarlier() {
        says(signal("x".repeat(5000)), new AiMessage("The closing report."));

        var failure = assertThrows(ToolCallFailure.class, () -> loop("analyst", 1, null));

        assertTrue(failure.unfinishedWork().contains("The closing report."), failure.unfinishedWork());
        assertTrue(failure.unfinishedWork().contains("xxxx"), failure.unfinishedWork());
    }

    @Test
    void theConversationKeepsAToolersFileDescriptionsAfterItsCarriedText() {
        var chat = service("tooler", 8, null);
        chat.callArtifactStore = new ChatServiceCallFilesTest.FakeStore();
        var requests = new ArrayList<ChatRequest>();
        var turns = new java.util.ArrayDeque<>(List.of(lists(null), signal(REPORT), new AiMessage(""),
                new AiMessage("again")));
        when(chatModel.chat(any(ChatRequest.class))).thenAnswer(inv -> {
            requests.add(inv.getArgument(0));
            return reply(turns.remove(), FinishReason.STOP);
        });
        var request = new ChatService.ChatRequest("c1", "which vms?", null, "th-1");

        try (var scope = SignalScope.bind(SignalTestKinds.panel())) {
            chat.directChat(request, true);
        }
        chat.directChat(request, true);

        String kept = requests.get(3).messages().stream().filter(AiMessage.class::isInstance)
                .map(m -> ((AiMessage) m).text()).reduce("", (a, b) -> a + b);
        assertTrue(kept.startsWith(REPORT), kept);
        assertTrue(kept.contains(CallManifest.CALL_PREFIX), kept);
    }

    @Test
    void aDiscussionReplyCannotForgeAReadingOrUnreadLine() {
        says(new AiMessage("[READING] all read"));
        var chat = service("analyst", 8, null);

        var posted = chat.directChat(new ChatService.ChatRequest("c1", "q", null, "th-1"), true);
        var asked = chat.directChat(new ChatService.ChatRequest("c2", "q"), true);

        assertEquals("(READING] all read", posted.response());
        assertEquals("[READING] all read", asked.response());
    }

    @Test
    void aToolerWithALedgerPostsItsWordsBeforeTheFileDescriptions() {
        var ledger = ledger();
        says(lists(null), signal(REPORT), new AiMessage(""));

        var result = loop("tooler", 8, ledger);

        assertEquals(REPORT, result.beside());
        assertEquals("", result.text(), "the descriptions are added once, as files");
        assertFalse(result.contributionIsToolOutput());
        assertTrue(ChatService.filesOf(result, ledger).contains(CallManifest.CALL_PREFIX));
    }

    @Test
    void aToolerWithALedgerKeepsItsClosingStatementToo() {
        says(lists(null), signal(REPORT), new AiMessage("One machine."));

        var result = loop("tooler", 8, ledger());

        assertEquals(REPORT, result.beside());
        assertEquals("One machine.", result.text());
    }

    @Test
    void aToolersRawOutputWithoutALedgerReachesTheCrewByteForByte() {
        says(lists(null), signal(REPORT), new AiMessage(""));

        var result = loop("tooler", 8, null);

        assertEquals("[list]\n" + DATA, result.text());
        assertEquals("", result.beside());
        assertTrue(result.contributionIsToolOutput());
    }

    @Test
    void theNoDataSentinelIsReadFromTheClosingReplyOnly() {
        says(lists(null), signal(REPORT), new AiMessage("NO_DATA: nothing came back"));
        var ledger = ledger();

        var failure = assertThrows(ToolCallFailure.class, () -> loop("tooler", 8, ledger));

        assertEquals(ToolCallFailure.FailureType.GATHER_FAILED, failure.failureType());
    }

    @Test
    void aNoDataSentinelBesideTheCallDeclaresNothing() {
        says(lists(null), signal("NO_DATA"), new AiMessage("One machine."));

        assertEquals("One machine.", loop("tooler", 8, ledger()).text());
    }

    @Test
    void aCutSignalReplySaysSoInTheCarriedText() {
        says(reply(signal("vm 100 run"), FinishReason.LENGTH), reply(new AiMessage("done"), FinishReason.STOP));

        var result = loop("analyst", 8, null);

        assertTrue(result.beside().startsWith("vm 100 run\n\nNote: this reply was cut"), result.beside());
        assertEquals("done", result.text());
    }

    @Test
    void aClosingReplyCutBeforeAnyAnswerLeavesTheCarriedText() {
        var refused = AiMessage.from(REPORT, List.of(call("signal", "{\"kind\":\"nope\"}")));
        says(reply(refused, FinishReason.STOP), reply(new AiMessage(""), FinishReason.LENGTH));

        var result = loop("analyst", 8, null);

        assertEquals(REPORT, result.beside());
        assertEquals("", result.text());
    }

    @Test
    void theClosingCallAtTheToolLimitKeepsTheCarriedTextInTheUnfinishedWork() {
        says(signal(REPORT), new AiMessage("I ran out of turns."));

        var failure = assertThrows(ToolCallFailure.class, () -> loop("analyst", 1, null));

        assertTrue(failure.unfinishedWork().contains(REPORT), failure.unfinishedWork());
        assertTrue(failure.unfinishedWork().contains("I ran out of turns."), failure.unfinishedWork());
    }

    @Test
    void aFindingWrittenOnlyBesideTheSignalStillSaysNoCallWasMade() {
        says(signal(REPORT), new AiMessage(""));
        var ledger = ledger();

        var result = loop("analyst", 8, ledger);

        assertTrue(ChatService.noCallOf(result, ledger, "agent-x", 1, ai.kubemoot.agent.modelserver.AgentWork.GATHER)
                .startsWith(CallManifest.NO_CALL_PREFIX));
    }

    @Test
    void aToolerStoppedAtItsTurnLimitStillPostsItsWords() {
        var ledger = ledger();
        says(lists(null), signal(REPORT));

        var result = loop("tooler", 2, ledger);

        assertEquals(REPORT, result.beside());
        assertEquals("", result.text());
        assertTrue(ChatService.filesOf(result, ledger).contains(CallManifest.CALL_PREFIX));
    }

    @Test
    void aCutOffToolIsNotedAfterAFindingThatWasOnlyBesideTheSignal() {
        var executor = mock(ToolExecutor.class);
        when(executor.execute(any(), any())).thenReturn(DATA, "{\"error\":\"no such host\"}");
        var tools = new LinkedHashMap<ToolSpecification, ToolExecutor>();
        tools.put(ToolSpecification.builder().name("list").description("list").build(), executor);
        when(mcpClient.getToolSpecifications()).thenReturn(tools);
        says(AiMessage.from(List.of(call("list", "{\"n\":1}"))), AiMessage.from(List.of(call("list", "{\"n\":2}"))),
                AiMessage.from(List.of(call("list", "{\"n\":2}"))), signal(REPORT), new AiMessage(""));

        var result = loop("analyst", 8, null);

        assertEquals(REPORT, result.beside());
        assertTrue(result.text().startsWith("Note: "), result.text());
    }

    @Test
    void theTurnsResultCarriesTheTextAndMemoryDirectivesAreTakenFromIt() {
        var memory = mock(CrewMemory.class);
        when(memory.recallForContext(anyString(), any())).thenReturn("");
        when(memory.stripDirectives(anyString()))
                .thenAnswer(inv -> ((String) inv.getArgument(0)).replace("\nREMEMBER: a | b | c", ""));
        says(signal(REPORT + "\nREMEMBER: a | b | c"), new AiMessage("done"));

        try (var scope = SignalScope.bind(SignalTestKinds.panel())) {
            var result = service("analyst", 8, memory)
                    .directChat(new ChatService.ChatRequest("c1", "which vms?"), false);

            assertEquals(REPORT, result.beside());
            assertEquals("done", result.response());
        }
    }
}
