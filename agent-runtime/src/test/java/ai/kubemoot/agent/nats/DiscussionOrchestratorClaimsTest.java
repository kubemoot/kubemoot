package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.rag.ResumeSearchClient;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.micrometer.core.instrument.simple.SimpleMeterRegistry;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.time.Instant;
import java.util.Optional;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/** What the synthesis reads of a finding: as sent with claims off, the checked claims with them on. */
class DiscussionOrchestratorClaimsTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String KEY = "gpu/001-nodes_list";
    private static final String FINDING = "Two nodes are ready.\n" + SourcedClaims.OPEN
            + "[{\"claim\":\"two ready\",\"refs\":[\"" + KEY + "\"]},{\"claim\":\"n3 is hot\",\"refs\":[]}]"
            + SourcedClaims.CLOSE + "\n[WORKSPACE agent=gpu calls=1 errors=0 prefix=gpu/]";

    private DiscussionOrchestrator orchestrator;

    @BeforeEach
    void setUp() {
        var properties = mock(AgentProperties.class);
        var discuss = mock(AgentProperties.Discuss.class);
        var triageModel = mock(AgentProperties.TriageModel.class);
        when(properties.discuss()).thenReturn(discuss);
        when(properties.agentName()).thenReturn("coordinator");
        when(properties.triageModel()).thenReturn(triageModel);
        when(triageModel.timeoutSeconds()).thenReturn(120);
        when(discuss.coordinator()).thenReturn(true);
        when(discuss.channels()).thenReturn(Optional.of("general"));
        orchestrator = new DiscussionOrchestrator(mock(NatsConnectionProvider.class), properties,
                mock(ChatService.class), new DiscussionMetrics(new SimpleMeterRegistry()),
                mock(LatencyTracker.class), mock(ResumeSearchClient.class));
    }

    private static DiscussionOrchestrator.ThreadState thread(JsonNode evidence) {
        var state = new DiscussionOrchestrator.ThreadState("t1");
        state.messages.add(new DiscussionOrchestrator.MessageRecord("coordinator", "thread_start", "which nodes?", "general",
                Instant.EPOCH));
        state.messages.add(new DiscussionOrchestrator.MessageRecord("gpu", "agree", FINDING, "general", Instant.EPOCH, false,
                evidence));
        return state;
    }

    private static SourcedClaims.Sources gpuProducedTheKey() {
        return new SourcedClaims.Sources() {
            @Override public boolean producedKey(String agent, String ref) { return agent.equals("gpu") && KEY.equals(ref); }
            @Override public boolean givenLabel(String agent, String ref) { return false; }
        };
    }

    @Test
    void withTheSwitchOffTheSynthesisReadsTheThreadExactlyAsBeforeClaimsExisted() throws Exception {
        JsonNode evidence = MAPPER.readTree("[{\"claim\":\"x\",\"refs\":[]},{\"tool\":\"t\",\"note\":\"n\"}]");
        String expected = "Discussion thread t1\nChannel: general\n\n"
                + "[thread_start]\n".replace("[thread_start]", DiscussionOrchestrator.threadLabel("thread_start", "coordinator")) + "which nodes?\n\n"
                + DiscussionOrchestrator.threadLabel("agree", "gpu") + "\n" + FINDING + "\n\n";
        // The default reading, as a crew that never set the switch has it.
        assertEquals(expected, orchestrator.formatThread(thread(evidence)));
        // And the reading explicitly off.
        orchestrator.useClaims(ClaimsReading.off());
        assertEquals(expected, orchestrator.formatThread(thread(evidence)));
        assertEquals(expected, orchestrator.formatThread(thread(null)));
    }

    @Test
    void withTheSwitchOnTheSynthesisReadsTheCheckedClaimsInPlaceOfTheBlock() {
        orchestrator.useClaims(new ClaimsReading(true, t -> gpuProducedTheKey(), null));
        String text = orchestrator.formatThread(thread(null));
        assertFalse(text.contains(SourcedClaims.OPEN), "the raw block is replaced: " + text);
        assertTrue(text.contains("Two nodes are ready."), text);
        assertTrue(text.contains("c1 SUPPORTED: two ready [" + KEY + "]"), text);
        assertTrue(text.contains("c2 UNSUPPORTED (no ref): n3 is hot"), text);
        assertTrue(text.contains("[WORKSPACE agent=gpu calls=1"), "the file descriptions stay");
    }

    @Test
    void aHarnessesClaimsReachTheSynthesisFromTheEvidenceMetadata() throws Exception {
        orchestrator.useClaims(new ClaimsReading(true, t -> gpuProducedTheKey(), null));
        var state = new DiscussionOrchestrator.ThreadState("t1");
        state.messages.add(new DiscussionOrchestrator.MessageRecord("gpu", "agree", "plain finding", "general", Instant.EPOCH,
                false, MAPPER.readTree("[{\"tool\":\"t\",\"note\":\"n\"},{\"claim\":\"a\",\"refs\":[\"" + KEY
                        + "\"]},{\"claim\":\"b\",\"refs\":[\"pve/001-x\"]}]")));
        String text = orchestrator.formatThread(state);
        assertTrue(text.contains("c1 SUPPORTED: a [" + KEY + "]"), text);
        assertTrue(text.contains("c2 UNSUPPORTED (not found: pve/001-x): b"), text);
        assertTrue(text.contains("plain finding"));
    }

    @Test
    void aFindingWithNoClaimReadsAsSentEvenWithTheSwitchOn() {
        orchestrator.useClaims(new ClaimsReading(true, t -> gpuProducedTheKey(), null));
        var state = new DiscussionOrchestrator.ThreadState("t1");
        state.messages.add(new DiscussionOrchestrator.MessageRecord("gpu", "agree", "just prose", "general", Instant.EPOCH));
        assertTrue(orchestrator.formatThread(state).contains(
                DiscussionOrchestrator.threadLabel("agree", "gpu") + "\njust prose\n\n"));
    }

    @Test
    void anEarlierFindingReplacedByARecheckIsStillToldAsReplaced() {
        orchestrator.useClaims(new ClaimsReading(true, t -> gpuProducedTheKey(), null));
        var state = thread(null);
        var replaced = state.messages.get(1).asReplaced();
        state.messages.set(1, replaced);
        String text = orchestrator.formatThread(state);
        assertTrue(text.contains("[EARLIER FINDING from gpu, replaced by its recheck below]"));
        assertFalse(text.contains("two ready"));
    }

    @Test
    void theSetOfSourcesIsAskedPerThread() {
        var asked = new java.util.ArrayList<String>();
        orchestrator.useClaims(new ClaimsReading(true, t -> {
            asked.add(t);
            return gpuProducedTheKey();
        }, null));
        orchestrator.formatThread(thread(null));
        assertEquals(java.util.List.of("t1"), asked);
        assertEquals(Set.of("t1"), Set.copyOf(asked));
    }

    // --- the coordinator path and the agent path read claims the same way ---

    private static final String SHARED_FINDING = "Two nodes are ready.\n" + SourcedClaims.OPEN
            + "[{\"claim\":\"two ready\",\"refs\":[\"" + KEY + "\"]},{\"claim\":\"n3 is hot\",\"refs\":[]},"
            + "{\"claim\":\"n4 is cordoned\",\"refs\":[\"gpu/099-nodes_list\"]}]" + SourcedClaims.CLOSE;

    private static java.util.List<String> marks(String text) {
        return text.lines().filter(l -> l.matches("c\\d+ .*")).toList();
    }

    private static String agentReview(ClaimsReading reading) throws Exception {
        var sub = new DiscussionSubscriberHelpersTest().subscriberFor("reviewer");
        sub.useClaims(reading);
        String finding = MAPPER.createObjectNode().put("messageType", "agree").put("threadId", "t1")
                .put("agentName", "gpu").put("messageId", "m1").put("content", SHARED_FINDING).toString();
        assertEquals(null, sub.admitForEvaluation(finding));
        var advisory = MAPPER.createObjectNode().put("messageType", "advisory_ready").put("threadId", "t1")
                .put("agentName", "coord").put("messageId", "m2").put("content", "c");
        advisory.set("metadata", MAPPER.readTree("{\"innerCircle\":[\"reviewer\"]}"));
        return sub.admitForEvaluation(advisory.toString()).conversation();
    }

    private String coordinatorSynthesis(ClaimsReading reading) {
        orchestrator.useClaims(reading);
        var state = new DiscussionOrchestrator.ThreadState("t1");
        state.messages.add(new DiscussionOrchestrator.MessageRecord("gpu", "agree", SHARED_FINDING, "general", Instant.EPOCH));
        return orchestrator.formatThread(state);
    }

    @Test
    void theCoordinatorAndTheAgentsGiveTheSameMarksForTheSameThread() throws Exception {
        var on = new ClaimsReading(true, t -> gpuProducedTheKey(), null);
        var coordinator = marks(coordinatorSynthesis(on));
        var agent = marks(agentReview(on));
        assertEquals(3, coordinator.size());
        assertEquals(coordinator, agent, "one path: the same marks on both sides");
        assertTrue(coordinator.get(0).contains("SUPPORTED: two ready") && !coordinator.get(0).contains("UNSUPPORTED"));
        assertTrue(coordinator.get(1).contains("UNSUPPORTED (no ref): n3 is hot"));
        assertTrue(coordinator.get(2).contains("UNSUPPORTED (not found: gpu/099-nodes_list): n4 is cordoned"));
    }

    @Test
    void withTheSwitchOffBothPathsGiveTheFindingUnchanged() throws Exception {
        var off = ClaimsReading.off();
        String coordinator = coordinatorSynthesis(off);
        String agent = agentReview(off);
        assertTrue(coordinator.contains(SHARED_FINDING), coordinator);
        assertTrue(agent.contains(SHARED_FINDING), agent);
        assertTrue(marks(coordinator).isEmpty() && marks(agent).isEmpty());
        assertFalse(agent.contains("--- Claims ---"), "no prompt note while off");
    }
}
