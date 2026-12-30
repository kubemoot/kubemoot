package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.modelserver.AgentWork;
import ai.kubemoot.agent.mcp.McpClientService;
import ai.kubemoot.agent.nats.AgentHeartbeatService;
import ai.kubemoot.agent.nats.DiscussionOrchestrator;
import ai.kubemoot.agent.rag.RagClient;
import com.fasterxml.jackson.databind.ObjectMapper;
import dev.langchain4j.agent.tool.ToolExecutionRequest;
import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.data.message.AiMessage;
import dev.langchain4j.data.message.ChatMessage;
import dev.langchain4j.data.message.UserMessage;
import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.response.ChatResponse;
import dev.langchain4j.model.output.TokenUsage;
import dev.langchain4j.service.tool.ToolExecutor;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.nio.charset.StandardCharsets;
import java.time.Instant;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.function.Function;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * Every tool result is stored as its own workspace object. A raw-output tooler's contribution is the
 * description of those files; any other agent's contribution is its own statement plus the same
 * description. The content of a file is never in the contribution.
 */
class ChatServiceCallFilesTest {

    private static final String THREAD = "t1";
    private static final String AGENT = "test-agent";

    private ChatModel chatModel;
    private McpClientService mcpClient;
    private FakeStore store;

    /** An in-memory workspace: keys are {@code ns/crew/<thread>/<agent>/<nnn>-<tool>}. */
    static final class FakeStore implements CallArtifactStore {
        final Map<String, byte[]> bodies = new LinkedHashMap<>();
        final Map<String, Map<String, String>> headers = new LinkedHashMap<>();
        int next;
        boolean failWrites;
        boolean failReserve;
        String failFor;
        boolean failWorkings;
        /** The stored results are gone (the bucket's TTL ran out): no call is found. */
        boolean expired;

        @Override
        public java.util.Optional<String> storedResult(String threadId, String agent, String tool, String arguments) {
            if (expired) {
                return java.util.Optional.empty();
            }
            String found = null;
            for (var e : bodies.entrySet()) {
                var h = headers.get(e.getKey());
                boolean working = e.getKey().endsWith(CallManifest.WORKING_SUFFIX);
                if (working && tool.equals(h.get(CallHeaders.TOOL_NAME))
                        && arguments.equals(new String(e.getValue(), StandardCharsets.UTF_8))) {
                    found = h.get(CallHeaders.WORKING_OF);
                }
            }
            var result = found == null ? null : headers.get(found);
            boolean usable = result != null && !"true".equals(result.get(CallHeaders.ERROR));
            return usable ? java.util.Optional.of(body(found)) : java.util.Optional.empty();
        }

        @Override
        public String threadPrefix(String threadId) {
            return "ns/crew/" + threadId + "/";
        }

        @Override
        public String reserveKey(String threadId, String agent, String tool) {
            if (failReserve) {
                return null;
            }
            return "ns/crew/" + threadId + "/" + agent + "/" + String.format("%03d", ++next) + "-" + tool;
        }

        @Override
        public boolean put(String threadId, String agent, String tool, String key, byte[] body,
                           Map<String, String> hdrs) {
            if (failWrites || tool.equals(failFor) || failWorkings && key.endsWith(CallManifest.WORKING_SUFFIX)) {
                return false;
            }
            bodies.put(key, body);
            headers.put(key, hdrs);
            return true;
        }

        String body(String key) {
            return new String(bodies.get(key), StandardCharsets.UTF_8);
        }

        /** The keys of the stored results, in the order written, without the calls' workings. */
        List<String> results() {
            return bodies.keySet().stream().filter(k -> !k.endsWith(CallManifest.WORKING_SUFFIX)).toList();
        }
    }

    @BeforeEach
    void setUp() {
        chatModel = mock(ChatModel.class);
        mcpClient = mock(McpClientService.class);
        store = new FakeStore();
    }

    private ChatService service() {
        var service = new ChatService(chatModel, mock(RagClient.class), mcpClient, mock(DiscussionOrchestrator.class),
                ChatServiceToolLoopTest.stubProperties(8, "tooler"),
                mock(AgentHeartbeatService.class), new ObjectMapper(),
                null, null, null, null, null, null, null, null, null);
        service.callArtifactStore = store;
        return service;
    }

    private void registerTools(Function<ToolExecutionRequest, String> body, String... names) {
        var tools = new LinkedHashMap<ToolSpecification, ToolExecutor>();
        for (String name : names) {
            var executor = mock(ToolExecutor.class);
            when(executor.execute(any(), any())).thenAnswer(inv -> body.apply(inv.getArgument(0)));
            tools.put(ToolSpecification.builder().name(name).description(name).build(), executor);
        }
        when(mcpClient.getToolSpecifications()).thenReturn(tools);
    }

    /** The model asks for all of {@code calls} in one turn, then answers with text. */
    private void modelCalls(ToolExecutionRequest... calls) {
        modelCallsThenSay("done", calls);
    }

    private void modelCallsThenSay(String finalText, ToolExecutionRequest... calls) {
        var first = mock(ChatResponse.class);
        when(first.aiMessage()).thenReturn(AiMessage.from(List.of(calls)));
        when(first.tokenUsage()).thenReturn(new TokenUsage(100, 20));
        var second = mock(ChatResponse.class);
        when(second.aiMessage()).thenReturn(new AiMessage(finalText));
        when(second.tokenUsage()).thenReturn(new TokenUsage(120, 5));
        when(chatModel.chat(any(ChatRequest.class))).thenReturn(first, second);
    }

    private static ToolExecutionRequest call(String id, String tool, String args) {
        return ToolExecutionRequest.builder().id(id).name(tool).arguments(args).build();
    }

    private static List<ChatMessage> question() {
        return new ArrayList<>(List.of(UserMessage.from("how many pods?")));
    }

    private ChatService.ToolLoopResult run(ChatService service, long window) {
        var ledger = ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty());
        var loop = service.callWithToolLoop(question(), chatModel, "s", "test", true, window, ledger);
        return withFiles(loop, ChatService.filesOf(loop, ledger));
    }

    /** What the agent posts: its statement leads when it wrote one, then the descriptions of its files. */
    private static ChatService.ToolLoopResult withFiles(ChatService.ToolLoopResult loop, String files) {
        String text = files.isEmpty() ? loop.text() : loop.text().isEmpty() ? files : loop.text() + "\n\n" + files;
        return new ChatService.ToolLoopResult(text, loop.modelText(), loop.contributionIsToolOutput(),
                loop.inputTokens(), loop.outputTokens(), loop.serverName(), loop.pickReason());
    }

    @Test
    void eachCallIsItsOwnObjectWithHeadersAndTheContributionIsTheManifest() {
        registerTools(r -> "{\"items\":[{\"a\":1},{\"a\":2},{\"a\":3}]}", "pods_list");
        modelCalls(call("call_9", "pods_list", "{\"namespace\":\"kube-system\"}"));
        Instant before = Instant.now();

        var result = run(service(), 0);

        assertEquals(1, store.results().size());
        String key = store.results().get(0);
        assertEquals("ns/crew/t1/test-agent/001-pods_list", key);
        assertEquals("{\"items\":[{\"a\":1},{\"a\":2},{\"a\":3}]}", store.body(key), "the tool's own text, no [tool] header");
        var h = store.headers.get(key);
        assertEquals("execute_tool", h.get(CallHeaders.OPERATION_NAME));
        assertEquals("pods_list", h.get(CallHeaders.TOOL_NAME));
        assertEquals("call_9", h.get(CallHeaders.TOOL_CALL_ID));
        assertEquals("{\"namespace\":\"kube-system\"}", h.get(CallHeaders.TOOL_CALL_ARGUMENTS));
        assertEquals(AGENT, h.get(CallHeaders.AGENT_NAME));
        assertEquals("false", h.get(CallHeaders.ERROR));
        assertNull(h.get(CallHeaders.ERROR_TYPE));
        assertEquals("3", h.get(CallHeaders.ROWS));
        assertEquals("application/json", h.get(CallHeaders.CONTENT_TYPE));
        assertEquals(String.valueOf(store.bodies.get(key).length), h.get(CallHeaders.BYTES));
        assertFalse(Instant.parse(h.get(CallHeaders.STARTED)).isBefore(before.minusSeconds(1)));
        assertNotNull(h.get(CallHeaders.DURATION_MS));

        assertFalse(result.contributionIsToolOutput(), "the tooler's own statement leads");
        assertTrue(result.text().startsWith("done\n\n[WORKSPACE agent=test-agent calls=1 errors=0 prefix=test-agent/]"),
                result.text());
        assertTrue(result.text().contains("[CALL key=test-agent/001-pods_list tool=pods_list call=test-agent/001-pods_list.call "
                + "args={\"namespace\":\"kube-system\"} type=application/json bytes=" + store.bodies.get(key).length
                + " rows=3 error=false fields=a]\n[RESULT]\n{\"items\":[{\"a\":1},{\"a\":2},{\"a\":3}]}\n[END RESULT]"),
                "a small result follows its description whole: " + result.text());
    }

    @Test
    void anErrorCallIsStoredAndFlaggedNextToAGoodOne() {
        registerTools(r -> r.name().equals("bad") ? "{\"error\": \"forbidden\"}" : "[{\"x\":1}]", "good", "bad");
        modelCalls(call("c1", "good", "{}"), call("c2", "bad", "{\"k\":1}"));

        var result = run(service(), 0);

        var keys = new ArrayList<>(store.results());
        assertEquals(2, keys.size());
        var bad = store.headers.get(keys.get(1));
        assertEquals("true", bad.get(CallHeaders.ERROR));
        assertEquals("tool_error", bad.get(CallHeaders.ERROR_TYPE));
        assertEquals("{\"error\": \"forbidden\"}", store.body(keys.get(1)));
        assertTrue(result.text().contains("calls=2 errors=1"), result.text());
        assertTrue(result.text().contains("tool=bad call=test-agent/002-bad.call args={\"k\":1} type=application/json bytes=22 rows=unknown error=true fields=error]"), result.text());
    }

    @Test
    void kubectlTableResultIsTypedAsTheTableAndItsRowsAreCountedByTheRuntime() {
        registerTools(r -> "NAME   READY\npod-a  1/1\npod-b  1/1", "pods_list");
        modelCalls(call("c1", "pods_list", "{}"));

        var result = run(service(), 0);

        var h = store.headers.values().iterator().next();
        assertEquals("text/plain; profile=aligned-table", h.get(CallHeaders.CONTENT_TYPE));
        assertEquals("2", h.get(CallHeaders.ROWS), "the lines below the header, counted in code, not by a model");
        assertTrue(result.text().contains("rows=2"));
        assertTrue(result.text().contains("type=text/plain; profile=aligned-table"), "the [CALL] line shows the stored type");
    }

    @Test
    void aMissingModelCallIdFallsBackToTheObjectName() {
        registerTools(r -> "[]", "pods_list");
        modelCalls(call(null, "pods_list", "{}"));

        run(service(), 0);

        assertEquals("001-pods_list", store.headers.values().iterator().next().get(CallHeaders.TOOL_CALL_ID));
    }

    @Test
    void aStandInForALargeResultNamesTheCallsArtifact() {
        registerTools(r -> "[" + "{\"row\":1},".repeat(3_000) + "{\"row\":2}]", "pods_list");
        var captured = new ArrayList<List<ChatMessage>>();
        var first = mock(ChatResponse.class);
        when(first.aiMessage()).thenReturn(AiMessage.from(List.of(call("c1", "pods_list", "{}"))));
        when(first.tokenUsage()).thenReturn(new TokenUsage(100, 20));
        var second = mock(ChatResponse.class);
        when(second.aiMessage()).thenReturn(new AiMessage("done"));
        when(second.tokenUsage()).thenReturn(new TokenUsage(120, 5));
        var responses = new ArrayList<>(List.of(first, second));
        when(chatModel.chat(any(ChatRequest.class))).thenAnswer(inv -> {
            captured.add(new ArrayList<>(((ChatRequest) inv.getArgument(0)).messages()));
            return responses.remove(0);
        });

        var result = run(service(), 2_000);

        String key = store.results().get(0);
        String prompt = captured.get(1).toString();
        assertTrue(prompt.contains("Stored as workspace artifact " + key + "."), prompt);
        assertTrue(ToolResultStandIn.isStandIn(prompt));
        assertTrue(store.body(key).length() > 30_000, "the object holds the full result");
        assertTrue(result.text().contains("[CALL key=test-agent/001-pods_list"), "the contribution is still the manifest");
        assertFalse(result.text().contains("[RESULT]"), "a result over its share stays in the file only");
    }

    /** A window smaller than the reply reserve, so no result fits it. */
    private static final long NO_ROOM_WINDOW = 1_000;

    private static final String BIG_LIST = "[" + "{\"row\":1},".repeat(3_000) + "{\"row\":2}]";

    private List<UnreadResult> unreadAfter(boolean tooler, long window) {
        var ledger = ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty());
        return service().callWithToolLoop(question(), chatModel, "s", "test", tooler, window, ledger)
                .tools().unread();
    }

    @Test
    void aResultReplacedByAStandInIsUnread() {
        registerTools(r -> BIG_LIST, "pods_list");
        modelCalls(call("c1", "pods_list", "{}"));

        var unread = unreadAfter(true, NO_ROOM_WINDOW);

        assertEquals(List.of(new UnreadResult("test-agent/001-pods_list", "pods_list", BIG_LIST.length(), 3_001)),
                unread);
    }

    @Test
    void aResultAdmittedWholeIsNotUnread() {
        registerTools(r -> "[{\"x\":1}]", "pods_list");
        modelCalls(call("c1", "pods_list", "{}"));

        assertEquals(List.of(), unreadAfter(true, 32_768));
    }

    @Test
    void anUnknownWindowAdmitsTheResultAndItIsStillUnreadWhenNotPosted() {
        registerTools(r -> BIG_LIST, "pods_list");
        modelCalls(call("c1", "pods_list", "{}"));

        assertEquals(List.of("test-agent/001-pods_list"),
                unreadAfter(true, 0).stream().map(UnreadResult::key).toList());
    }

    /** 8 KB of YAML: within a 32768-token context, over one result's share of the discussion. */
    private static final String RELEASES = "- name: release\n  chartVersion: 0.1.0\n".repeat(200);

    @Test
    void aToolersResultItSawWholeButDidNotPostIsUnread() {
        registerTools(r -> RELEASES, "helm_list");
        modelCallsThenSay("The call returned 200 releases. All rows were reported.", call("c1", "helm_list", "{}"));

        var unread = unreadAfter(true, 32_768);

        assertEquals(List.of(new UnreadResult("test-agent/001-helm_list", "helm_list", RELEASES.length(), -1)),
                unread);
    }

    @Test
    void severalResultsOfOneTurnAreUnreadWhereNotPosted() {
        registerTools(r -> "small".equals(r.name()) ? "[{\"x\":1}]" : RELEASES, "helm_list", "small", "repos");
        modelCalls(call("c1", "helm_list", "{}"), call("c2", "small", "{}"), call("c3", "repos", "{}"));

        assertEquals(List.of("test-agent/001-helm_list", "test-agent/003-repos"),
                unreadAfter(true, 32_768).stream().map(UnreadResult::key).toList());
    }

    @Test
    void aNonToolerThatSawAResultWholeKeepsNothingUnread() {
        registerTools(r -> RELEASES, "helm_list");
        modelCalls(call("c1", "helm_list", "{}"));

        assertEquals(List.of(), unreadAfter(false, 32_768));
    }

    @Test
    void anErrorAWorkspaceReadingAndAPostedResultAreNotUnread() {
        registerTools(r -> switch (r.name()) {
            case "failing" -> "{\"error\": \"" + "boom ".repeat(400) + "\"}";
            case "workspace_query" -> BIG_LIST;
            default -> "[{\"x\":1}]";
        }, "failing", "workspace_query", "pods_list");
        modelCalls(call("c1", "failing", "{}"), call("c2", "workspace_query", "{}"), call("c3", "pods_list", "{}"));

        assertEquals(List.of(), unreadAfter(true, NO_ROOM_WINDOW));
    }

    @Test
    void anAgentToldToAskForLessKeepsNothingUnread() {
        registerTools(r -> BIG_LIST, "pods_list");
        modelCalls(call("c1", "pods_list", "{}"));

        assertEquals(List.of(), unreadAfter(false, NO_ROOM_WINDOW));
    }

    @Test
    void aReadingTurnIsAskedForLessAndLeavesNothingUnread() {
        assertTrue(service().contributesRawOutput(), "a tooler's turn contributes its output");
        try (var reading = ReadingScope.bind()) {
            assertFalse(service().contributesRawOutput(), "its reading turn answers with what it found");
            registerTools(r -> BIG_LIST, "workspace_query");
            modelCalls(call("c1", "workspace_query", "{\"artifacts\":{\"p\":\"k8s/001-pods_list\"}}"));

            assertEquals(List.of(), unreadAfter(service().contributesRawOutput(), NO_ROOM_WINDOW));
            assertEquals(java.util.Set.of(), reading.keys(), "a result refused as too large was not read");
        }
    }

    @Test
    void aReadingTurnOffersTheWorkspaceToolsAloneAndRefusesAnyOtherAsUnknown() {
        var ran = new java.util.concurrent.atomic.AtomicInteger();
        registerTools(r -> "[{\"x\":" + ran.incrementAndGet() + "}]", "workspace_head", "workspace_list", "pods_list",
                "execute_code");
        var offered = new ArrayList<List<String>>();
        var results = new ArrayList<String>();
        var first = mock(ChatResponse.class);
        when(first.aiMessage()).thenReturn(AiMessage.from(List.of(call("c1", "pods_list", "{}"))));
        when(first.tokenUsage()).thenReturn(new TokenUsage(100, 20));
        var second = mock(ChatResponse.class);
        when(second.aiMessage()).thenReturn(new AiMessage("done"));
        when(second.tokenUsage()).thenReturn(new TokenUsage(120, 5));
        when(chatModel.chat(any(ChatRequest.class))).thenAnswer(inv -> {
            ChatRequest request = inv.getArgument(0);
            offered.add(request.toolSpecifications().stream().map(ToolSpecification::name).toList());
            request.messages().stream()
                    .filter(dev.langchain4j.data.message.ToolExecutionResultMessage.class::isInstance)
                    .forEach(m -> results.add(((dev.langchain4j.data.message.ToolExecutionResultMessage) m).text()));
            return offered.size() == 1 ? first : second;
        });

        try (var reading = ReadingScope.bind()) {
            unreadAfter(false, 32_768);
        }

        assertEquals(List.of("workspace_head", "workspace_list"), offered.get(0));
        assertEquals(0, ran.get(), "the tool was not run");
        assertTrue(results.stream().anyMatch(t -> t.contains("Unknown tool: pods_list")), results.toString());
    }

    @Test
    void theKeysOfSuccessfulWorkspaceReadsAreNoted() {
        registerTools(r -> r.arguments().contains("broken") ? "{\"error\": \"no such key\"}" : "[{\"x\":1}]",
                "workspace_grep", "workspace_query", "workspace_list", "pods_list");
        modelCalls(call("c1", "workspace_grep", "{\"key\":\"k8s/001-pods_list\",\"pattern\":\"Running\"}"),
                call("c2", "workspace_query", "{\"artifacts\":{\"a\":\"k8s/*-nodes_list\",\"b\":\"k8s/002-top\"}}"),
                call("c3", "workspace_grep", "{\"key\":\"broken/001-x\"}"),
                call("c4", "workspace_list", "{\"key\":\"k8s/003-listed\"}"),
                call("c5", "pods_list", "{\"key\":\"k8s/004-other\"}"),
                call("c6", "workspace_query", "not json"));

        try (var reading = ReadingScope.bind()) {
            unreadAfter(false, 32_768);

            assertEquals(java.util.Set.of("k8s/001-pods_list", "k8s/*-nodes_list", "k8s/002-top"), reading.keys());
        }
        assertFalse(ReadingScope.active());
    }

    @Test
    void aResultThatCouldNotBeStoredIsNotListedAsUnread() {
        store.failWrites = true;
        registerTools(r -> BIG_LIST, "pods_list");
        modelCalls(call("c1", "pods_list", "{}"));

        assertEquals(List.of(), unreadAfter(true, NO_ROOM_WINDOW));
    }

    @Test
    void aFailedWriteIsNamedNotStoredAndNoResultDataIsPosted() {
        store.failWrites = true;
        registerTools(r -> "[{\"x\":1}]", "pods_list");
        modelCalls(call("c1", "pods_list", "{\"namespace\":\"a\"}"));

        var result = run(service(), 0);

        assertTrue(result.text().contains("calls=1 errors=0"), result.text());
        assertTrue(result.text().contains("[NOT STORED tool=pods_list args={\"namespace\":\"a\"} error=false"), result.text());
        assertFalse(result.text().contains("{\"x\":1}"), "the result data is not posted");
        assertFalse(result.text().contains("[CALL key="), result.text());
        assertTrue(CallManifest.NOT_STORED_LINE.matcher(result.text()).find());
    }

    @Test
    void aWriteThatFailsForOneCallLeavesTheOtherCallsStored() {
        registerTools(r -> "[{\"x\":1}]", "pods_list", "nodes_list");
        modelCalls(call("c1", "pods_list", "{}"), call("c2", "nodes_list", "{}"));
        store.failFor = "nodes_list";

        var result = run(service(), 0);

        assertEquals(1, store.results().size());
        assertTrue(result.text().contains("[CALL key=test-agent/001-pods_list"), result.text());
        assertTrue(result.text().contains("[NOT STORED tool=nodes_list"), result.text());
        assertTrue(result.text().contains("prefix=test-agent/]"), result.text());
    }

    @Test
    void anAgentThatReadsItsResultsPostsItsOwnTextAndTheFileDescriptionsApart() {
        registerTools(r -> "{\"items\":[{\"a\":1},{\"a\":2}]}", "pods_list");
        modelCalls(call("c1", "pods_list", "{\"namespace\":\"kube-system\"}"));
        var service = service();
        var ledger = ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty());

        var result = service.callWithToolLoop(question(), chatModel, "s", "test", false, 0L, ledger);

        assertEquals("done", result.text(), "the statement is the model's text only");
        assertFalse(result.contributionIsToolOutput());
        String files = ChatService.filesOf(result, ledger);
        assertTrue(files.contains("[CALL key=test-agent/001-pods_list tool=pods_list"), files);
        assertTrue(files.contains("rows=2"), files);
        assertTrue(files.contains("[RESULT]\n{\"items\":[{\"a\":1},{\"a\":2}]}\n[END RESULT]"),
                "a small result is posted with the descriptions: " + files);
    }

    /** The model asks for one more call each turn (never repeating one), with {@code text} beside it. */
    private void modelNeverFinishes(String text) {
        var turn = new java.util.concurrent.atomic.AtomicInteger();
        when(chatModel.chat(any(ChatRequest.class))).thenAnswer(inv -> {
            var response = mock(ChatResponse.class);
            var request = call("c" + turn.incrementAndGet(), "pods_list", "{\"i\":" + turn.get() + "}");
            when(response.aiMessage()).thenReturn(text == null
                    ? AiMessage.from(List.of(request)) : AiMessage.from(text, List.of(request)));
            when(response.tokenUsage()).thenReturn(new TokenUsage(100, 20));
            return response;
        });
    }

    @Test
    void anAgentAtItsTurnLimitFailsAndKeepsItsCallLinesAndSaysItDidNotFinish() {
        registerTools(r -> "{\"items\":[{\"a\":1}]}", "pods_list");
        modelNeverFinishes(null);
        var ledger = ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty());

        var failure = assertThrows(ToolCallFailure.class,
                () -> service().callWithToolLoop(question(), chatModel, "s", "test", false, 0L, ledger));

        assertEquals(ToolCallFailure.FailureType.ITERATIONS_EXHAUSTED, failure.failureType());
        String content = failure.postedContent();
        assertTrue(content.contains("Did not finish within its turn limit of 8"), content);
        assertTrue(content.contains("[CALL key=test-agent/001-pods_list"), content);
        assertTrue(content.contains("[WORKSPACE agent=test-agent calls=8"), content);
        assertFalse(content.contains("Unfinished text"), "no text was written, none is invented: " + content);
    }

    /** As modelNeverFinishes while it is offered tools; a call that offers none is answered with {@code report}. */
    private List<ChatRequest> modelReportsWhenAskedToStop(String report) {
        var seen = new ArrayList<ChatRequest>();
        var turn = new java.util.concurrent.atomic.AtomicInteger();
        when(chatModel.chat(any(ChatRequest.class))).thenAnswer(inv -> {
            ChatRequest asked = inv.getArgument(0);
            seen.add(asked);
            var response = mock(ChatResponse.class);
            boolean offered = asked.toolSpecifications() != null && !asked.toolSpecifications().isEmpty();
            var request = call("c" + turn.incrementAndGet(), "pods_list", "{\"i\":" + turn.get() + "}");
            when(response.aiMessage()).thenReturn(offered
                    ? AiMessage.from(List.of(request)) : AiMessage.from(report));
            when(response.tokenUsage()).thenReturn(new TokenUsage(100, 20));
            return response;
        });
        return seen;
    }

    @Test
    void anAgentAtItsTurnLimitIsAskedOnceForWhatItFoundAndOffersNoMoreTools() {
        registerTools(r -> "{\"items\":[{\"a\":1}]}", "pods_list");
        var seen = modelReportsWhenAskedToStop("eleven pods, the rest not established");

        var failure = assertThrows(ToolCallFailure.class,
                () -> service().callWithToolLoop(question(), chatModel, "s", "test", false, 0L, null));

        assertTrue(failure.closingReport());
        assertEquals(ToolCallFailure.FailureType.ITERATIONS_EXHAUSTED, failure.failureType());
        assertTrue(failure.postedContent().contains("eleven pods, the rest not established"), failure.postedContent());
        assertEquals(9, seen.size(), "eight iterations and one closing call");
    }

    @Test
    void theClosingCallLeavesTheAgentsToolFiguresAsTheyWere() throws Exception {
        registerTools(r -> "{}", "pods_list");
        modelReportsWhenAskedToStop("nothing found");
        var service = service();
        var field = ChatService.class.getDeclaredField("contextMeter");
        field.setAccessible(true);
        var meter = (ai.kubemoot.agent.context.ContextMeter) field.get(service);
        meter.promptRendered("p");

        assertThrows(ToolCallFailure.class,
                () -> service.callWithToolLoop(question(), chatModel, "s", "test", false, 0L, null));

        assertEquals(1, meter.snapshot().orElseThrow().tools());
    }

    @Test
    void anAgentThatStillAsksForToolsAtTheClosingCallMadeNoReport() {
        registerTools(r -> "{\"items\":[{\"a\":1}]}", "pods_list");
        modelNeverFinishes("still looking");

        var failure = assertThrows(ToolCallFailure.class,
                () -> service().callWithToolLoop(question(), chatModel, "s", "test", false, 0L, null));

        assertFalse(failure.closingReport());
    }

    @Test
    void aTurnWhoseDiscussionEndedMakesNoFurtherModelOrToolCall() {
        var ran = new java.util.concurrent.atomic.AtomicInteger();
        registerTools(r -> {
            ran.incrementAndGet();
            return "{\"items\":[]}";
        }, "pods_list");
        var seen = modelReportsWhenAskedToStop("unused");

        assertThrows(TurnStoppedException.class, () -> service().callWithToolLoop(question(), chatModel, "s", "test",
                false, 0L, null, () -> ran.get() >= 2));

        assertEquals(2, seen.size());
        assertEquals(2, ran.get());
    }

    @Test
    void aDiscussionThatEndsWhileTheModelAnswersRunsNoneOfItsToolCalls() {
        var ran = new java.util.concurrent.atomic.AtomicInteger();
        registerTools(r -> {
            ran.incrementAndGet();
            return "{}";
        }, "pods_list");
        var seen = modelReportsWhenAskedToStop("unused");

        assertThrows(TurnStoppedException.class, () -> service().callWithToolLoop(question(), chatModel, "s", "test",
                false, 0L, null, () -> !seen.isEmpty()));

        assertEquals(0, ran.get());
    }

    @Test
    void theThreadsEndReachesTheLoopThroughTheDiscussionCall() {
        registerTools(r -> "{}", "pods_list");
        var seen = modelReportsWhenAskedToStop("unused");
        var wait = mock(ai.kubemoot.agent.modelserver.CapacityWait.class);
        when(wait.threadEnded()).thenAnswer(inv -> !seen.isEmpty());
        var service = service();
        var request = new ChatService.ChatRequest("c1", "how many pods?", null, "t1");

        assertThrows(TurnStoppedException.class, () -> service.directChat(request, true, wait));

        assertEquals(1, seen.size());
    }

    @Test
    void textWrittenBeforeTheLimitIsKeptLabelledUnfinished() {
        registerTools(r -> "{\"items\":[{\"a\":1}]}", "pods_list");
        modelNeverFinishes("the count is 3");
        var ledger = ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty());

        var failure = assertThrows(ToolCallFailure.class,
                () -> service().callWithToolLoop(question(), chatModel, "s", "test", false, 0L, ledger));

        String content = failure.postedContent();
        assertTrue(content.contains("Unfinished text from its latest reply (not a final answer):\nthe count is 3"),
                content);
        assertTrue(content.indexOf("the count is 3") < content.indexOf("[CALL key="), content);
    }

    @Test
    void anAgentAtItsTurnLimitWithNoCallsStillFailsWithTheStatementOnly() {
        var failure = new ToolCallFailure(ToolCallFailure.FailureType.ITERATIONS_EXHAUSTED, null, null, 8,
                "Did not finish within its turn limit of 8 tool-loop iterations; this is not a final answer.");

        assertEquals("", failure.unfinishedWork());
        assertEquals(failure.getMessage(), failure.postedContent());
    }

    @Test
    void unfinishedTextIsCappedAndLabelledFirst() {
        registerTools(r -> "{\"items\":[{\"a\":1}]}", "pods_list");
        modelNeverFinishes("w".repeat(10_000));
        var ledger = ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty());

        var failure = assertThrows(ToolCallFailure.class,
                () -> service().callWithToolLoop(question(), chatModel, "s", "test", false, 0L, ledger));

        String work = failure.unfinishedWork();
        assertTrue(work.startsWith("Unfinished text from its latest reply (not a final answer):\n"), work);
        assertTrue(work.indexOf("[CALL key=") - work.indexOf('\n') < 2_200, "the text is capped before the calls");
        assertTrue(work.contains("[CALL key=test-agent/001-pods_list"), "the call lines are kept whole");
    }

    @Test
    void unfinishedTextIsKeptWhenTheLoopHasNoLedger() {
        registerTools(r -> "{\"items\":[]}", "pods_list");
        modelNeverFinishes("partial count 2");

        var failure = assertThrows(ToolCallFailure.class,
                () -> service().callWithToolLoop(question(), chatModel, "s", "test", false, 0L, null));

        assertEquals("Unfinished text from its latest reply (not a final answer):\npartial count 2",
                failure.unfinishedWork());
    }

    @Test
    void aFailureBuiltWithNullWorkHasNoWork() {
        var failure = new ToolCallFailure(ToolCallFailure.FailureType.ITERATIONS_EXHAUSTED, null, null, 8, "m", null);

        assertEquals("", failure.unfinishedWork());
        assertEquals("m", failure.postedContent());
    }

    @Test
    void aFinishedAgentIsUnchangedByTheTurnLimitHandling() {
        registerTools(r -> "{\"items\":[{\"a\":1}]}", "pods_list");
        modelCalls(call("c1", "pods_list", "{}"));
        var ledger = ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty());

        var result = service().callWithToolLoop(question(), chatModel, "s", "test", false, 0L, ledger);

        assertEquals("done", result.text());
        assertFalse(ChatService.filesOf(result, ledger).contains("turn limit"));
    }

    @Test
    void aToolersStatementLeadsAndTheDescriptionsOfItsFilesFollow() {
        registerTools(r -> "[{\"x\":1}]", "pods_list");
        modelCalls(call("c1", "pods_list", "{}"));
        var ledger = ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty());

        var result = service().callWithToolLoop(question(), chatModel, "s", "test", true, 0L, ledger);

        assertEquals("done", result.text(), "what the tooler found, in its own words");
        assertFalse(result.contributionIsToolOutput());
        assertTrue(ChatService.filesOf(result, ledger).startsWith("[WORKSPACE agent=test-agent calls=1"));
    }

    @Test
    void aToolerThatDeclaresAToolGapPostsTheNeedAndNotAnAgreement() {
        registerTools(r -> "[{\"x\":1}]", "pods_list");
        modelCallsThenSay("TOOL_GAP: a Proxmox tool", call("c1", "pods_list", "{}"));

        var result = run(service(), 0);

        assertTrue(result.text().startsWith("TOOL_GAP: a Proxmox tool"), result.text());
        assertFalse(result.contributionIsToolOutput());
    }

    @Test
    void aToolerWhoseFinalTextEchoesItsInstructionsPostsTheDescriptionsNotTheEcho() {
        registerTools(r -> "[{\"x\":1}]", "pods_list");
        modelCallsThenSay("   ", call("c1", "pods_list", "{}"));

        var result = run(service(), 0);

        assertTrue(result.text().startsWith("[WORKSPACE agent=test-agent calls=1"), result.text());
    }

    @Test
    void aFailedCallNextToAGoodOneStaysInThePostedDescriptionsWhateverTheToolerStated() {
        registerTools(r -> r.name().equals("bad") ? "{\"error\": \"boom\"}" : "[{\"x\":1}]", "good", "bad");
        modelCallsThenSay("1 pod listed", call("c1", "good", "{}"), call("c2", "bad", "{}"));

        var result = run(service(), 0);

        assertTrue(result.text().startsWith("1 pod listed\n\n[WORKSPACE"), result.text());
        assertTrue(result.text().contains("error=true"), "the failure is described: " + result.text());
        assertTrue(result.text().contains("[FAILED RESULT]"), "its error text is posted: " + result.text());
    }

    @Test
    void aToolerThatWroteNoStatementPostsTheDescriptionsAlone() {
        registerTools(r -> "[{\"x\":1}]", "pods_list");
        modelCallsThenSay(" ", call("c1", "pods_list", "{}"));
        var ledger = ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty());

        var result = service().callWithToolLoop(question(), chatModel, "s", "test", true, 0L, ledger);

        assertTrue(result.contributionIsToolOutput());
        assertTrue(result.text().startsWith("[WORKSPACE agent=test-agent calls=1"), result.text());
    }

    @Test
    void anAgentThatCalledNoToolHasNoFiles() {
        var ledger = ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty());
        var result = new ChatService.ToolLoopResult("text", "text", false, 1, 1, "s", "r");

        assertEquals("", ChatService.filesOf(result, ledger));
        assertEquals("", ChatService.filesOf(result, null));
    }

    @Test
    void anAgentWithToolsThatCalledNone_saysSoInItsFinding() {
        var ledger = ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty());
        var result = new ChatService.ToolLoopResult("There are 12 pods.", "x", false, 1, 1, "s", "r");

        String line = ChatService.noCallOf(result, ledger, AGENT, 8, AgentWork.GATHER);

        assertTrue(line.startsWith(CallManifest.NO_CALL_PREFIX + AGENT + " tools=8"), line);
        assertTrue(CallManifest.NO_CALL_LINE.matcher(line).matches(), "one line, closed by a bracket");
    }

    @Test
    void aGathererOrCalculatorThatCalledNone_carriesTheMarker() {
        var ledger = ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty());
        var result = new ChatService.ToolLoopResult("There are 12 pods.", "x", false, 1, 1, "s", "r");

        assertTrue(ChatService.noCallOf(result, ledger, AGENT, 8, AgentWork.GATHER).startsWith(CallManifest.NO_CALL_PREFIX));
        assertTrue(ChatService.noCallOf(result, ledger, AGENT, 8, AgentWork.CALCULATE).startsWith(CallManifest.NO_CALL_PREFIX));
    }

    @Test
    void noMarker_forAnswerWorkNullWorkOrAnUnknownWord() {
        var ledger = ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty());
        var result = new ChatService.ToolLoopResult("The answer.", "x", false, 1, 1, "s", "r");

        assertEquals("", ChatService.noCallOf(result, ledger, AGENT, 8, AgentWork.ANSWER), "the coordinator's answer is no finding");
        assertEquals("", ChatService.noCallOf(result, ledger, AGENT, 8, null));
        assertEquals("", ChatService.noCallOf(result, ledger, AGENT, 8, "nonsense"));
    }

    @Test
    void aReviewerThatCalledNone_carriesNoMarker_whateverItsName() {
        var ledger = ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty());
        var review = new ChatService.ToolLoopResult("Verdict: agree. The ranking holds: ...", "x", false, 1, 1, "s", "r");

        assertEquals("", ChatService.noCallOf(review, ledger, AGENT, 8, AgentWork.FACT_CHECK), "a reviewer shows its working inline");
        assertEquals("", ChatService.noCallOf(review, ledger, "curator", 8, AgentWork.FACT_CHECK));
    }

    @Test
    void noNoCallLine_whenTheAgentCalledAToolWasOfferedNoneWroteNothingOrKeepsNoLedger() {
        var ledger = ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty());
        ledger.recordCall(new ToolCallLedger.Call("pods_list", "c1", "{}", Instant.now(), 5), "ok", false, 1000);
        var wrote = new ChatService.ToolLoopResult("text", "x", false, 1, 1, "s", "r");
        var silent = new ChatService.ToolLoopResult(" ", "x", false, 1, 1, "s", "r");
        var emptyLedger = ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty());

        assertEquals("", ChatService.noCallOf(wrote, ledger, AGENT, 8, AgentWork.GATHER), "it called a tool");
        assertEquals("", ChatService.noCallOf(wrote, emptyLedger, AGENT, 0, AgentWork.GATHER), "it was offered no tool");
        assertEquals("", ChatService.noCallOf(silent, emptyLedger, AGENT, 8, AgentWork.GATHER), "it wrote nothing");
        assertEquals("", ChatService.noCallOf(wrote, null, AGENT, 8, AgentWork.GATHER), "no ledger: a tooler that keeps its raw output");
    }

    @Test
    void everyCallAnError_theGatherStillFails() {
        registerTools(r -> "{\"error\": \"boom\"}", "pods_list");
        modelCalls(call("c1", "pods_list", "{}"));

        var failure = assertThrows(ToolCallFailure.class, () -> run(service(), 0));

        assertEquals(ToolCallFailure.FailureType.GATHER_FAILED, failure.failureType());
    }

    @Test
    void withoutALedger_theContributionIsTheGluedOutputAndNothingIsStored() {
        registerTools(r -> "[{\"x\":1}]", "pods_list", "nodes_list");
        modelCalls(call("c1", "pods_list", "{}"), call("c2", "nodes_list", "{}"));

        var result = service().callWithToolLoop(question(), chatModel, "s", "test", true, 0L);

        assertEquals("[pods_list]\n[{\"x\":1}]\n\n[nodes_list]\n[{\"x\":1}]", result.text());
        assertTrue(store.bodies.isEmpty());
    }

    private ChatService serviceWithRole(String role) {
        var service = new ChatService(chatModel, mock(RagClient.class), mcpClient, mock(DiscussionOrchestrator.class),
                ChatServiceToolLoopTest.stubProperties(8, role),
                mock(AgentHeartbeatService.class), new ObjectMapper(),
                null, null, null, null, null, null, null, null, null);
        service.callArtifactStore = store;
        return service;
    }

    private ChatService.ChatResult chatInThread(ChatService service, String threadId) {
        return service.directChat(new ChatService.ChatRequest("c1", "how many pods?", null, threadId), true);
    }

    @Test
    void aDiscussionAnswerKeepsTheStatementAndCarriesTheFileDescriptionsApart() {
        registerTools(r -> "{\"items\":[{\"a\":1},{\"a\":2}]}", "pods_list");
        modelCalls(call("c1", "pods_list", "{\"namespace\":\"a\"}"));

        var result = chatInThread(serviceWithRole("analyst"), THREAD);

        assertEquals("done", result.response());
        assertTrue(result.files().contains("[CALL key=test-agent/001-pods_list tool=pods_list"), result.files());
        assertEquals(1, store.results().size(), "an agent that is not a tooler stores its calls too");
    }

    @Test
    void aToolersDiscussionAnswerLeadsWithItsStatementThenTheDescriptions() {
        registerTools(r -> "[{\"x\":1}]", "pods_list");
        modelCalls(call("c1", "pods_list", "{}"));

        var result = chatInThread(serviceWithRole("tooler"), THREAD);

        assertEquals("done", result.response(), "the statement");
        assertTrue(result.files().startsWith("[WORKSPACE agent=test-agent calls=1"), result.files());
        assertTrue(result.files().contains("[RESULT]\n[{\"x\":1}]\n[END RESULT]"),
                "a small result is posted with its description: " + result.files());
    }

    @Test
    void anAnswerOutsideADiscussionStoresNothing() {
        registerTools(r -> "[{\"x\":1}]", "pods_list");
        modelCalls(call("c1", "pods_list", "{}"));

        var result = chatInThread(serviceWithRole("analyst"), null);

        assertEquals("", result.files());
        assertTrue(store.bodies.isEmpty());
    }

    @Test
    void aLoopHasALedgerOnlyWithAStoreAndAThread() {
        assertNull(ToolCallLedger.forLoop(null, THREAD, AGENT, java.util.OptionalLong.empty()));
        assertNull(ToolCallLedger.forLoop(store, null, AGENT, java.util.OptionalLong.empty()));
        assertNull(ToolCallLedger.forLoop(store, " ", AGENT, java.util.OptionalLong.empty()));
        assertNotNull(ToolCallLedger.forLoop(store, THREAD, AGENT, java.util.OptionalLong.empty()));
    }

    private final java.util.concurrent.atomic.AtomicInteger toolRuns = new java.util.concurrent.atomic.AtomicInteger();

    private void registerCountingTool(String result) {
        registerTools(r -> {
            toolRuns.incrementAndGet();
            return result;
        }, "pods_list");
    }

    /** The first turn runs the tool and stores its result; the recheck turn then runs inside {@link RecheckScope}. */
    private ChatService.ToolLoopResult firstRunThenRecheck(String firstArgs, String recheckArgs) {
        var first = service();
        modelCalls(call("c1", "pods_list", firstArgs));
        run(first, 0);
        modelCalls(call("c2", "pods_list", recheckArgs));
        try (var ignored = RecheckScope.bind()) {
            return run(service(), 0);
        }
    }

    @Test
    void aRecheckRereadsTheStoredResultAndDoesNotCallTheSameToolWithTheSameArgumentsAgain() {
        registerCountingTool("[{\"n\":1},{\"n\":2}]");

        var result = firstRunThenRecheck("{\"ns\":\"a\"}", "{\"ns\":\"a\"}");

        assertEquals(1, toolRuns.get(), "the tool ran for the first turn only");
        assertTrue(result.text().contains("[{\"n\":1},{\"n\":2}]"), "the recheck sees the stored result: " + result.text());
    }

    @Test
    void aRecheckStillCallsTheToolWithNewArguments() {
        registerCountingTool("[{\"n\":1}]");

        firstRunThenRecheck("{\"ns\":\"a\"}", "{\"ns\":\"b\"}");

        assertEquals(2, toolRuns.get(), "new arguments ask for new evidence");
    }

    @Test
    void aRecheckCallsTheToolWhenTheStoredResultHasExpired() {
        registerCountingTool("[{\"n\":1}]");
        var first = service();
        modelCalls(call("c1", "pods_list", "{}"));
        run(first, 0);
        store.expired = true;
        modelCalls(call("c2", "pods_list", "{}"));

        try (var ignored = RecheckScope.bind()) {
            run(service(), 0);
        }

        assertEquals(2, toolRuns.get(), "a missing result is a miss, never an error");
    }

    @Test
    void aRecheckDoesNotReuseAToolError() {
        registerTools(r -> {
            toolRuns.incrementAndGet();
            return r.name().equals("bad") ? "{\"error\": \"forbidden\"}" : "[{\"x\":1}]";
        }, "good", "bad");
        modelCalls(call("c1", "good", "{}"), call("c2", "bad", "{}"));
        run(service(), 0);
        modelCalls(call("c3", "good", "{}"), call("c4", "bad", "{}"));

        try (var ignored = RecheckScope.bind()) {
            run(service(), 0);
        }

        assertEquals(3, toolRuns.get(), "the good call is re-read, the failed one runs again: it may succeed now");
    }

    @Test
    void anOrdinaryTurnCallsTheToolEvenWhenItsResultIsStored() {
        registerCountingTool("[{\"n\":1}]");
        modelCalls(call("c1", "pods_list", "{}"));
        run(service(), 0);
        modelCalls(call("c2", "pods_list", "{}"));

        run(service(), 0);

        assertEquals(2, toolRuns.get(), "only a recheck re-reads");
    }

    @Test
    void theRecheckScopeEndsWithItsTurn() {
        assertFalse(RecheckScope.active());
        try (var outer = RecheckScope.bind()) {
            try (var inner = RecheckScope.bind()) {
                assertTrue(RecheckScope.active());
            }
            assertTrue(RecheckScope.active(), "the outer turn is still a recheck");
        }
        assertFalse(RecheckScope.active());
    }
}
