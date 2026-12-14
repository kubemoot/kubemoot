package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.config.AgentProperties;
import io.nats.client.Connection;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Optional;

import static ai.kubemoot.agent.nats.PromptPartsSupport.commonPrefix;
import static ai.kubemoot.agent.nats.PromptPartsSupport.sortedLines;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/** An agent's triage prompt begins with what is the same for every thread and ends with the thread's own line. */
class DiscussionSubscriberPromptOrderTest {

    private static final CrewScope SCOPE = CrewScope.of("ns-test", "crew-x");
    private static final String TECHNOLOGIES_LINE = "The coordinator identified these relevant areas: ";

    private static DiscussionSubscriber subscriber(List<String> toolNames) {
        var chat = mock(ChatService.class);
        when(chat.getToolNames(org.mockito.ArgumentMatchers.nullable(ai.kubemoot.agent.requester.Caller.class)))
                .thenReturn(toolNames);
        var props = mock(AgentProperties.class);
        when(props.agentName()).thenReturn("tooler");
        when(props.agentDescription()).thenReturn("Reads Kubernetes metrics");
        var discuss = mock(AgentProperties.Discuss.class);
        when(discuss.triagePrompt()).thenReturn(Optional.empty());
        when(props.discuss()).thenReturn(discuss);
        var natsProvider = mock(NatsConnectionProvider.class);
        when(natsProvider.getConnection()).thenReturn(mock(Connection.class));
        when(natsProvider.scope()).thenReturn(SCOPE);
        var metrics = new DiscussionMetrics(new io.micrometer.core.instrument.simple.SimpleMeterRegistry());
        return new DiscussionSubscriber(natsProvider, chat, metrics, props);
    }

    private static void advise(DiscussionSubscriber subscriber, String thread, String technologies) {
        subscriber.handleMessageForTest(SCOPE.broadcastSubject(thread),
                "{\"messageType\":\"advisory_ready\",\"threadId\":\"" + thread + "\",\"agentName\":\"coord\","
                        + "\"content\":\"x\",\"metadata\":{\"technologies\":" + technologies + "},"
                        + "\"messageId\":\"m-" + thread + "\"}");
    }

    /** The template as it was before the thread's line moved to the end. */
    private static String before(String technologies) {
        return "You are agent 'tooler': Reads Kubernetes metrics\n"
                + "Your available tools: pods_top, resources_list\n\n"
                + TECHNOLOGIES_LINE + technologies + "\n\n"
                + "Based on the conversation below, could your tools or expertise\n"
                + "contribute to answering it?\n\n"
                + "Reply with EXACTLY one of:\n"
                + "- CONTRIBUTE - if your tools or knowledge can help answer this question\n"
                + "- NOTHING_TO_ADD - if this is outside your expertise or you have nothing useful to add\n\n"
                + "Do not explain your reasoning. Reply with only one of the above.";
    }

    @Test
    void theTriagePromptHoldsTheSamePartsAsBefore() {
        var subscriber = subscriber(List.of("pods_top", "resources_list"));
        advise(subscriber, "t1", "[\"kubernetes\",\"proxmox\"]");
        assertEquals(sortedLines(before("kubernetes, proxmox")), sortedLines(subscriber.buildTriagePrompt("t1")));
    }

    @Test
    void theTriagePromptsOfTwoThreadsShareEverythingButTheThreadsOwnLine() {
        var subscriber = subscriber(List.of("pods_top", "resources_list"));
        advise(subscriber, "t1", "[\"kubernetes\"]");
        advise(subscriber, "t2", "[\"proxmox\",\"storage\"]");
        String a = subscriber.buildTriagePrompt("t1");
        String b = subscriber.buildTriagePrompt("t2");
        String shared = commonPrefix(a, b);
        assertTrue(shared.endsWith("Reply with only one of the above.\n\n" + TECHNOLOGIES_LINE),
                "the prompts differ only after the thread's own line begins");
        assertTrue(shared.startsWith("You are agent 'tooler'"));
        assertTrue(a.endsWith("kubernetes") && b.endsWith("proxmox, storage"));
    }

    @Test
    void aThreadWithNoTechnologiesYetEndsWithThePlaceholderText() {
        var subscriber = subscriber(List.of());
        assertTrue(subscriber.buildTriagePrompt("none").endsWith(TECHNOLOGIES_LINE + "(not yet determined)"));
    }
}
