package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.config.AgentProperties;
import io.nats.client.KeyValue;
import io.nats.client.api.KeyValueEntry;
import org.junit.jupiter.api.Test;

import java.nio.file.Path;
import java.util.List;
import java.util.Optional;
import java.util.concurrent.atomic.AtomicLong;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * A seat that joins the crew while a thread runs is found as the owner of its domain: the coordinator reads the
 * crew's resumes from the bus at each concern, never a copy taken when the thread began.
 */
class ReengagementSeatJoinTest extends CoordinatorThreadTestBase {

    private static final String THREAD = "t-seat-join";
    private static final String SEAT = "hypervisor-seat";
    private static final String CLAIM = "the 5090 is idle";
    private static final String EVIDENCE = "k8s-metrics/001-query shows 91 percent";
    private static final String BEFORE = """
            [{"name":"k8s-metrics","role":"tooler","domains":["kubernetes","metrics"],"tools":["query"]},
             {"name":"proxmox-pve","role":"tooler","domains":["Proxmox VE"],"tools":["qm"]}]
            """;
    private static final String AFTER = """
            [{"name":"k8s-metrics","role":"tooler","domains":["kubernetes","metrics"],"tools":["query"]},
             {"name":"proxmox-pve","role":"tooler","domains":["Proxmox VE"],"tools":["qm"]},
             {"name":"hypervisor-seat","role":"tooler","domains":["hypervisor firmware"],"tools":["qm"]}]
            """;

    private final AtomicReference<String> resumes = new AtomicReference<>(BEFORE);
    private final AtomicLong revision = new AtomicLong(1);

    @Override
    protected boolean withBus() {
        return true;
    }

    @Override
    protected String crewResumesPath(Path written) {
        return written.resolveSibling("no-such-file.json").toString();
    }

    @Override
    protected void configureProperties(AgentProperties properties) {
        when(properties.crew()).thenReturn(Optional.of("crew"));
    }

    @Override
    protected void configureDiscuss(AgentProperties.Discuss discuss) {
        when(discuss.recheckMaxRounds()).thenReturn(Optional.of(1));
        when(chatService.simpleLlmCallWithTokens(any(), anyString())).thenAnswer(call -> {
            String prompt = call.getArgument(1);
            return new ChatService.SimpleLlmResult(prompt.contains("Discussion thread") ? "Done." : selection, 100, 20);
        });
    }

    /** The operator's resume key: its value and revision change when an agent joins the crew. */
    private void serveResumesFromTheBus() throws Exception {
        var kv = mock(KeyValue.class);
        when(kv.get(anyString())).thenAnswer(call -> {
            var entry = mock(KeyValueEntry.class);
            when(entry.getValue()).thenReturn(resumes.get().getBytes(java.nio.charset.StandardCharsets.UTF_8));
            when(entry.getRevision()).thenReturn(revision.get());
            return entry;
        });
        when(natsProvider.getConnection().keyValue(anyString())).thenReturn(kv);
    }

    private void seatJoins() {
        resumes.set(AFTER);
        revision.incrementAndGet();
    }

    @Test
    void aSeatThatJoinsMidThreadIsReconvenedWhenAQuestionNamesItsDomain() throws Exception {
        serveResumesFromTheBus();
        selection = "{\"selected\":[\"k8s-metrics\"],\"brief\":\"GPU utilization.\",\"technologies\":[\"kubernetes\"],\"skills\":[]}";
        send(THREAD, "human", "thread_start", "What's GPU utilization on rig0?", "{\"crew\":\"crew\",\"namespace\":\"ns\"}");
        advanceThroughAdvisory(THREAD);

        seatJoins();
        send(THREAD, "k8s-metrics", "concern", "needs the hypervisor firmware level to verify this",
                "{\"signal\":\"concern\",\"signalKind\":\"concern\",\"signalDoubted\":\"" + CLAIM
                        + "\",\"signalContradiction\":\"" + EVIDENCE + "\",\"signalDomains\":[\"hypervisor firmware\"]}");

        List<String> owners = publishedOfType("question_asked").stream()
                .filter(p -> p.body().path("metadata").path("reengaged").asBoolean(false))
                .map(p -> p.body().path("metadata").path("innerCircle").path(0).asText()).toList();
        assertEquals(List.of(SEAT), owners, "the seat that joined after the thread began owns the domain");
        assertTrue(orchestrator.threadForTest(THREAD).pendingEvaluations.containsKey(SEAT),
                "the phase waits for the seat by state");
    }
}
