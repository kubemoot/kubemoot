package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.mcp.McpClientService;
import ai.kubemoot.agent.nats.AgentHeartbeatService;
import ai.kubemoot.agent.nats.DiscussionOrchestrator;
import ai.kubemoot.agent.rag.RagClient;
import ai.kubemoot.agent.requester.Caller;
import ai.kubemoot.agent.requester.Principal;
import com.fasterxml.jackson.databind.ObjectMapper;
import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.data.message.AiMessage;
import dev.langchain4j.data.message.SystemMessage;
import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.response.ChatResponse;
import dev.langchain4j.model.output.TokenUsage;
import dev.langchain4j.service.tool.ToolExecutor;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.mockito.AdditionalAnswers;
import org.mockito.ArgumentCaptor;

import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.doReturn;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/**
 * The tools a turn offers are the ones its person may use. The tool client answers per caller; the
 * turn's tool list, the system prompt's tool names and the model request carry that answer and
 * nothing else, and a turn with no verified person keeps the agent's shared list.
 */
class ChatServicePersonToolsTest {

    private static final String ALICE = "alice-principal-id";
    private static final String BOB = "bob-principal-id";
    private static final String ASK = "ask_experts";
    private static final String SEARCH = "search";

    private ChatModel chatModel;
    private McpClientService mcpClient;
    private ArgumentCaptor<ChatRequest> sent;

    @BeforeEach
    void setUp() {
        chatModel = mock(ChatModel.class);
        mcpClient = mock(McpClientService.class);
        when(mcpClient.getToolSpecifications()).thenAnswer(call -> tools(SEARCH, ASK, "get_pods"));
        when(mcpClient.servesPerson(any())).thenAnswer(call -> {
            Caller caller = call.getArgument(0);
            return caller != null && caller.principal() != null && caller.principal().id() != null;
        });
        when(mcpClient.getToolSpecifications(any(Caller.class))).thenAnswer(call -> {
            Caller caller = call.getArgument(0);
            return ALICE.equals(caller.principal().id()) ? tools(SEARCH, ASK, "get_pods") : tools(SEARCH, "get_pods");
        });
        var response = mock(ChatResponse.class);
        when(response.aiMessage()).thenReturn(new AiMessage("answer"));
        when(response.tokenUsage()).thenReturn(new TokenUsage(10, 5));
        sent = ArgumentCaptor.forClass(ChatRequest.class);
        when(chatModel.chat(sent.capture())).thenReturn(response);
    }

    private static Map<ToolSpecification, ToolExecutor> tools(String... names) {
        var out = new LinkedHashMap<ToolSpecification, ToolExecutor>();
        for (String name : names) {
            out.put(ToolSpecification.builder().name(name).description(name).build(), mock(ToolExecutor.class));
        }
        return out;
    }

    private ChatService service() {
        var base = ChatServiceToolLoopTest.stubProperties(3, "tooler");
        var props = mock(AgentProperties.class, AdditionalAnswers.delegatesTo(base));
        doReturn(Optional.of("Your tools: ${agent.tools}")).when(props).systemPrompt();
        var rag = mock(RagClient.class);
        when(rag.queryForContext(anyString())).thenReturn("");
        return new ChatService(chatModel, rag, mcpClient, mock(DiscussionOrchestrator.class), props,
                mock(AgentHeartbeatService.class), new ObjectMapper(),
                null, null, null, null, null, null, null, null, null);
    }

    private static Caller person(String conversation, String id) {
        return new Caller(conversation, new Principal("subscriber", "oidc", id, null));
    }

    private ChatService.ChatRequest ask(Caller caller) {
        return new ChatService.ChatRequest("conv-1", "tell me", null, null, null, null, caller);
    }

    private List<String> offeredToTheModel() {
        return sent.getValue().toolSpecifications().stream().map(ToolSpecification::name).sorted().toList();
    }

    private String systemPromptOfTheRequest() {
        return sent.getValue().messages().stream().filter(SystemMessage.class::isInstance)
                .map(m -> ((SystemMessage) m).text()).findFirst().orElse("");
    }

    @Test
    void eachPersonsTurnOffersTheirOwnToolsToTheModelAndNamesOnlyThemInThePrompt() {
        var service = service();

        service.directChat(ask(person("conv-alice", ALICE)), true);
        assertEquals(List.of("get_pods", ASK, SEARCH).stream().sorted().toList(), offeredToTheModel());
        assertTrue(systemPromptOfTheRequest().contains(ASK));

        service.directChat(ask(person("conv-bob", BOB)), true);
        assertEquals(List.of("get_pods", SEARCH), offeredToTheModel());
        assertFalse(systemPromptOfTheRequest().contains(ASK),
                "a tool the person cannot use is not named to the model: " + systemPromptOfTheRequest());
        assertTrue(systemPromptOfTheRequest().contains("get_pods"));
    }

    @Test
    void aTurnWithNoPersonKeepsTheSharedListAndNeverAsksForAPersonsList() {
        var service = service();

        service.directChat(ask(null), true);

        assertEquals(List.of("get_pods", ASK, SEARCH).stream().sorted().toList(), offeredToTheModel());
        verify(mcpClient, never()).getToolSpecifications(any(Caller.class));
    }

    @Test
    void aPersonsToolsDoNotOutliveTheirTurn() {
        var service = service();

        service.directChat(ask(person("conv-bob", BOB)), true);
        assertEquals(List.of("get_pods", SEARCH), offeredToTheModel());
        service.directChat(ask(null), true);

        assertTrue(offeredToTheModel().contains(ASK), "the next turn, with no person, is back on the shared list");
    }

    @Test
    void theToolNamesForACallerAreThatCallersAndTheSharedNamesForNone() {
        var service = service();

        assertEquals(List.of(SEARCH, "get_pods"), service.getToolNames(person("conv-bob", BOB)));
        assertEquals(List.of(SEARCH, ASK, "get_pods"), service.getToolNames(person("conv-alice", ALICE)));
        assertEquals(List.of(SEARCH, ASK, "get_pods"), service.getToolNames((Caller) null));
    }

    @Test
    void aTurnThatServesAPersonDoesNotChangeTheSharedList() {
        var service = service();
        service.directChat(ask(person("conv-bob", BOB)), true);

        assertEquals(List.of(SEARCH, ASK, "get_pods"), service.getToolNames());
    }
}
