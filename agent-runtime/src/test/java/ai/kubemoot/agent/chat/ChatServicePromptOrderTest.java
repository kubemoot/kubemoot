package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.mcp.McpClientService;
import ai.kubemoot.agent.memory.CrewMemory;
import ai.kubemoot.agent.nats.AgentHeartbeatService;
import ai.kubemoot.agent.nats.DiscussionOrchestrator;
import ai.kubemoot.agent.rag.RagClient;
import ai.kubemoot.agent.requester.Requester;
import com.fasterxml.jackson.databind.ObjectMapper;
import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.service.tool.ToolExecutor;
import org.junit.jupiter.api.Test;
import org.mockito.AdditionalAnswers;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.doReturn;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * An agent's tool turn builds its system message with the parts that are the same for every call first
 * (its PromptModules, the turn context line), then the parts that change per call; the tool list is
 * sorted whatever order the tools arrive in.
 */
class ChatServicePromptOrderTest {

    private static final String PROMPT = "DEFINE DOMAIN tooler\nASSERT tools: ${agent.tools}";
    private static final Requester TODAY = new Requester("UTC", null, "2026-12-14");

    private static ChatService service(List<String> toolNames, CrewMemory memory) {
        var props = mock(AgentProperties.class,
                AdditionalAnswers.delegatesTo(ChatServiceToolLoopTest.stubProperties(3, "tooler")));
        doReturn(Optional.of(PROMPT)).when(props).systemPrompt();
        var mcp = mock(McpClientService.class);
        var specs = new LinkedHashMap<ToolSpecification, ToolExecutor>();
        for (String name : toolNames) {
            specs.put(ToolSpecification.builder().name(name).description(name).build(), mock(ToolExecutor.class));
        }
        when(mcp.getToolSpecifications()).thenReturn(specs);
        return new ChatService(mock(dev.langchain4j.model.chat.ChatModel.class), mock(RagClient.class), mcp,
                mock(DiscussionOrchestrator.class), props, mock(AgentHeartbeatService.class), new ObjectMapper(),
                null, null, memory, null, null, null, null, null, null);
    }

    private static CrewMemory memoryReturning(String recalled) {
        var memory = mock(CrewMemory.class);
        when(memory.recallForContext(anyString(), any())).thenReturn(recalled);
        return memory;
    }

    private static String message(ChatService service, String rag, String thread) {
        return service.buildSystemMessage(rag, thread, "question", TODAY, null);
    }

    private static List<String> lines(String text) {
        var parts = new ArrayList<>(Arrays.asList(text.split("\n")));
        parts.removeIf(String::isBlank);
        Collections.sort(parts);
        return parts;
    }

    @Test
    void theSystemMessageHoldsTheSamePartsAsBefore() {
        var service = service(List.of("pods_top"), memoryReturning("REMEMBER: gpu | rig0 | RTX"));
        String text = message(service, "RAG: a doc", "thread-1");
        String turnLine = service.turnContextLine(TODAY, null);
        var expected = lines("DEFINE DOMAIN tooler\nASSERT tools: pods_top\n\n" + turnLine + "\n\nRAG: a doc\n\n"
                + "REMEMBER: gpu | rig0 | RTX\nDiscussion context: threadId=thread-1");
        assertEquals(expected, lines(text));
    }

    @Test
    void twoCallsWithDifferentQuestionsShareTheModulesAndTheTurnLineAsTheirPrefix() {
        var service = service(List.of("pods_top"), memoryReturning(""));
        String a = message(service, "pods context", "thread-1");
        String b = message(service, "nodes context", "thread-2");
        String stable = "DEFINE DOMAIN tooler\nASSERT tools: pods_top\n\n" + service.turnContextLine(TODAY, null) + "\n\n";
        assertTrue(a.startsWith(stable) && b.startsWith(stable));
        int shared = 0;
        while (a.charAt(shared) == b.charAt(shared)) {
            shared++;
        }
        assertTrue(shared >= stable.length());
        assertTrue(!a.substring(0, shared).contains("context"), "the retrieved context is not part of the shared prefix");
    }

    @Test
    void theToolListRendersInTheSameOrderWhateverOrderTheToolsArriveIn() {
        var forward = service(List.of("b_tool", "a_tool", "c_tool"), null);
        var reversed = service(List.of("c_tool", "a_tool", "b_tool"), null);
        String one = message(forward, null, null);
        assertEquals(one, message(reversed, null, null));
        assertTrue(one.contains("a_tool, b_tool, c_tool"));
    }

    @Test
    void theToolSetOffersItsSpecsSortedByName() {
        var input = new LinkedHashMap<ToolSpecification, ToolExecutor>();
        for (String name : List.of("zeta", "alpha", "mid")) {
            input.put(ToolSpecification.builder().name(name).description(name).build(), mock(ToolExecutor.class));
        }
        var names = ChatService.ToolSet.of(input).specs().stream().map(ToolSpecification::name).toList();
        assertEquals(List.of("alpha", "mid", "zeta"), names);
    }
}
