package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.context.ContextMeter;
import ai.kubemoot.agent.mcp.McpClientService;
import ai.kubemoot.agent.nats.AgentHeartbeatService;
import ai.kubemoot.agent.nats.DiscussionOrchestrator;
import ai.kubemoot.agent.rag.RagClient;
import com.fasterxml.jackson.databind.ObjectMapper;
import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.data.message.AiMessage;
import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.request.json.JsonObjectSchema;
import dev.langchain4j.model.chat.response.ChatResponse;
import dev.langchain4j.model.output.TokenUsage;
import dev.langchain4j.service.tool.ToolExecutor;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.mockito.AdditionalAnswers;
import org.mockito.ArgumentCaptor;

import java.nio.file.Files;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.doReturn;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/** The context figures an agent measures as it builds its prompt, offers its tools and calls its model. */
class ChatServiceContextTest {

    private static final String PROMPT = "ASSERT you answer plainly.\nNEVER guess. Tools: ${agent.tools}.";

    private ChatModel chatModel;
    private final Map<ToolSpecification, ToolExecutor> offered = new LinkedHashMap<>();
    private AgentHeartbeatService heartbeat;

    @BeforeEach
    void setUp() {
        chatModel = mock(ChatModel.class);
        heartbeat = mock(AgentHeartbeatService.class);
    }

    private void reply(TokenUsage usage) {
        var response = mock(ChatResponse.class);
        when(response.aiMessage()).thenReturn(new AiMessage("answer"));
        when(response.tokenUsage()).thenReturn(usage);
        when(chatModel.chat(any(ChatRequest.class))).thenReturn(response);
    }

    private ToolSpecification offer(String name) {
        var spec = ToolSpecification.builder().name(name).description("Does " + name)
                .parameters(JsonObjectSchema.builder().addStringProperty("q", "query").build()).build();
        offered.put(spec, mock(ToolExecutor.class));
        return spec;
    }

    private ChatService service() throws Exception {
        var mcp = mock(McpClientService.class);
        when(mcp.getToolSpecifications()).thenAnswer(call -> Map.copyOf(offered));
        var file = Files.createTempFile("system", ".txt");
        file.toFile().deleteOnExit();
        Files.writeString(file, PROMPT);
        var props = mock(AgentProperties.class, AdditionalAnswers.delegatesTo(ChatServiceToolLoopTest.stubProperties(3, "analyst")));
        doReturn(Optional.of(file.toString())).when(props).systemPromptFile();
        var rag = mock(RagClient.class);
        when(rag.queryForContext(anyString())).thenReturn("");
        return new ChatService(chatModel, rag, mcp, mock(DiscussionOrchestrator.class), props, heartbeat,
                new ObjectMapper(), null, null, null, null, null, null, null, null, null);
    }

    private ContextMeter meterOf() {
        var captor = ArgumentCaptor.forClass(ContextMeter.class);
        verify(heartbeat).reportContextFrom(captor.capture());
        return captor.getValue();
    }

    @Test
    void theAgentReportsItsPromptAndToolSizesBeforeItsFirstCall() throws Exception {
        offer("execute_code");
        var spec = offer("workspace_query");
        var service = service();

        var s = meterOf().snapshot().orElseThrow();
        String rendered = "ASSERT you answer plainly.\nNEVER guess. Tools: execute_code, workspace_query.";
        assertEquals(rendered.length(), s.promptChars(), "the prompt as rendered, tool names filled in");
        assertEquals(2, s.tools());
        assertTrue(s.toolChars() > 2 * ("{\"name\":\"" + spec.name() + "\"").length());
        assertTrue(s.models().isEmpty(), "no call yet, so no token figure");
    }

    @Test
    void theSizesMatchWhatTheModelReceives() throws Exception {
        offer("execute_code");
        reply(new TokenUsage(777, 5));
        var service = service();
        service.directChat(new ChatService.ChatRequest("c-1", "hello"), false);

        var captor = ArgumentCaptor.forClass(ChatRequest.class);
        verify(chatModel).chat(captor.capture());
        var sent = captor.getValue();
        var system = sent.messages().stream().filter(dev.langchain4j.data.message.SystemMessage.class::isInstance)
                .map(m -> ((dev.langchain4j.data.message.SystemMessage) m).text()).findFirst().orElseThrow();
        var s = meterOf().snapshot().orElseThrow();
        assertTrue(system.startsWith("ASSERT you answer plainly.\nNEVER guess. Tools: execute_code."));
        assertEquals(1, sent.toolSpecifications().size());
        assertEquals(sent.toolSpecifications().size(), s.tools());
        var probe = new ContextMeter();
        probe.toolsOffered(sent.toolSpecifications());
        probe.promptRendered("");
        assertEquals(probe.snapshot().orElseThrow().toolChars(), s.toolChars(), "the tool list sent, measured the same way");
    }

    @Test
    void tokensComeFromTheServersUsageAfterACall() throws Exception {
        reply(new TokenUsage(777, 5));
        var service = service();
        service.directChat(new ChatService.ChatRequest("c-1", "hello"), false);
        service.directChat(new ChatService.ChatRequest("c-2", "hello"), false);

        var models = meterOf().snapshot().orElseThrow().models();
        assertEquals(1, models.size());
        assertEquals(777, models.get(0).lastPromptTokens());
        assertEquals(777, models.get(0).avgPromptTokens());
        assertEquals(2, models.get(0).samples());
    }

    @Test
    void aServerThatReturnsNoUsageLeavesNoTokenFigures() throws Exception {
        reply(null);
        var service = service();
        service.directChat(new ChatService.ChatRequest("c-1", "hello"), false);

        var s = meterOf().snapshot().orElseThrow();
        assertTrue(s.models().isEmpty());
        assertEquals(List.of(), s.models());
    }
}
