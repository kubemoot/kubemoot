package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.config.AgentProperties;
import com.fasterxml.jackson.databind.JsonNode;
import org.junit.jupiter.api.Test;

import java.time.Instant;
import java.util.List;
import java.util.Optional;
import java.util.Set;
import java.util.concurrent.CopyOnWriteArrayList;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.when;

/**
 * A concern that names the domains it touches re-convenes their owners. The replay is thread c6a6fe2d:
 * a metrics agent's concern needs Proxmox host access, and the Proxmox agent, which declares that
 * domain, had stood aside because the question read as a metrics question.
 */
class ReengagementThreadTest extends CoordinatorThreadTestBase {

    private static final String THREAD = "t-reengage";
    private static final String METRICS = "k8s-metrics";
    private static final String PROXMOX = "proxmox-pve";
    private static final String WORKLOADS = "k8s-workloads";
    private static final String ANALYST = "k8s-analyst";
    private static final String PVE_REVIEWER = "pve-reviewer";
    private static final String CLAIM = "the 5090 is idle";
    private static final String EVIDENCE = "k8s-metrics/001-query shows 91 percent";
    private static final String CONCERN = "needs Proxmox host access to verify PCIe passthrough";
    private static final String ANSWER = "the passthrough shows the 5090 bound to the VM; no host API tool, so no utilization";

    private final List<String> synthesisPrompts = new CopyOnWriteArrayList<>();

    @Override
    protected boolean withBus() {
        return true;
    }

    @Override
    protected String resumesJson() {
        return """
                [{"name":"k8s-metrics","role":"tooler","domains":["kubernetes","metrics","GPU utilization"],"tools":["query"]},
                 {"name":"proxmox-pve","role":"tooler","domains":["Proxmox VE","PCIe passthrough"],"tools":["qm"]},
                 {"name":"k8s-workloads","role":"tooler","domains":["workloads"],"tools":["resources_list"]},
                 {"name":"edge-a","role":"tooler","domains":["edge"]},{"name":"edge-b","role":"tooler","domains":["edge"]},
                 {"name":"edge-c","role":"tooler","domains":["edge"]},{"name":"edge-d","role":"tooler","domains":["edge"]},
                 {"name":"k8s-analyst","role":"analyst","description":"Reads what the toolers gathered","tools":[]},
                 {"name":"pve-reviewer","role":"analyst","domains":["Proxmox VE"],"tools":[]}]
                """;
    }

    @Override
    protected void configureDiscuss(AgentProperties.Discuss discuss) {
        when(discuss.reviewConvene()).thenReturn(Optional.of("domain"));
        when(discuss.recheckMaxRounds()).thenReturn(Optional.of(1));
        when(chatService.simpleLlmCallWithTokens(any(), anyString())).thenAnswer(call -> {
            String prompt = call.getArgument(1);
            if (prompt.contains("Discussion thread")) {
                synthesisPrompts.add(prompt);
                return new ChatService.SimpleLlmResult("The 5090 is passed through.", 100, 20);
            }
            return new ChatService.SimpleLlmResult(selection, 100, 20);
        });
    }

    private DiscussionOrchestrator.ThreadState state() {
        return orchestrator.threadForTest(THREAD);
    }

    private void toEvaluation() throws Exception {
        toEvaluation("\"k8s-metrics\",\"proxmox-pve\"");
        send(THREAD, PROXMOX, "stand_aside", "", null);
    }

    private void toEvaluation(String selected) throws Exception {
        selection = "{\"selected\":[" + selected + "],\"brief\":\"GPU utilization on rig0.\","
                + "\"technologies\":[\"kubernetes\"],\"skills\":[]}";
        send(THREAD, "human", "thread_start", "What's GPU utilization on rig0?",
                "{\"crew\":\"crew\",\"namespace\":\"ns\"}");
        advanceThroughAdvisory(THREAD);
    }

    private static String domains(String... names) {
        return "[" + String.join(",", java.util.Arrays.stream(names).map(n -> "\"" + n + "\"").toList()) + "]";
    }

    private void concern(String agent, String content, String domainsJson) throws Exception {
        send(THREAD, agent, "concern", content, "{\"signal\":\"concern\",\"signalKind\":\"concern\","
                + "\"signalDoubted\":\"" + CLAIM + "\",\"signalContradiction\":\"" + EVIDENCE + "\","
                + "\"signalDomains\":" + domainsJson + "}");
    }

    private List<RecordedBody> reengagements() {
        return publishedOfType("question_asked").stream()
                .filter(p -> p.body().path("metadata").path("reengaged").asBoolean(false))
                .map(p -> new RecordedBody(p.body())).toList();
    }

    private record RecordedBody(JsonNode body) {
        String owner() {
            return body.path("metadata").path("innerCircle").path(0).asText();
        }

        String id() {
            return body.path("metadata").path("questionId").asText();
        }
    }

    private void checkWithoutSettling() {
        orchestrator.checkThreadTransition(state(), Instant.now().plusSeconds(60));
    }

    private List<CoordinatorEvent> events(String type) {
        return forThread(THREAD).stream().filter(e -> e.type().equals(type)).toList();
    }

    @Test
    void aConcernInAStoodAsideOwnersDomainReconvenesItAndItsAnswerClosesTheConcern() throws Exception {
        toEvaluation();

        concern(METRICS, CONCERN, domains("Proxmox"));

        var relayed = reengagements();
        assertEquals(1, relayed.size());
        assertEquals(PROXMOX, relayed.get(0).owner(), "the owner is re-convened alone");
        assertEquals(METRICS, relayed.get(0).body().path("metadata").path("askedBy").asText());
        assertTrue(relayed.get(0).body().path("content").asText().contains(CONCERN), "the concern is the brief");
        assertTrue(state().pendingEvaluations.containsKey(PROXMOX));
        checkWithoutSettling();
        assertEquals(DiscussionOrchestrator.Phase.EVALUATING, state().phase,
                "every convened agent has signalled, yet the phase waits for the owner");
        agreesNow(THREAD, "the log and the live state agree after the re-engagement");

        send(THREAD, PROXMOX, "agree", ANSWER, "{\"answers\":\"" + relayed.get(0).id() + "\"}");

        assertEquals(ANSWER, state().agreeSignals.get(PROXMOX), "its answer replaces its stand-aside");
        assertFalse(state().standAsideSignals.contains(PROXMOX));
        assertTrue(publishedOfType("question_answered").isEmpty(), "nobody is woken with the answer");
        assertFalse(state().recheck.inProgress());
        assertTrue(state().concernSignals.containsKey(METRICS), "the concern stands on the table");
        agreesNow(THREAD, "the log and the live state agree after the answer");
        BusContractTest.assertMessageConforms(relayed.get(0).body());

        settle(THREAD, EVALUATION_TO_REVIEW);
        await(() -> state().phase != DiscussionOrchestrator.Phase.EVALUATING, "the thread did not move on: " + timeline);
    }

    @Test
    void theSynthesisSeesTheOwnersStatedReasonWhenItCannotHelp() throws Exception {
        toEvaluation();
        concern(METRICS, CONCERN, domains("Proxmox"));
        var id = reengagements().get(0).id();

        send(THREAD, PROXMOX, "stand_aside", "I have no host API tool, so I cannot check this.",
                "{\"answers\":\"" + id + "\"}");
        assertFalse(state().recheck.inProgress(), "a stated reason closes the concern too");

        var context = DiscussionOrchestrator.buildSignalContext(state(), 0, resumesJson());
        assertTrue(context.contains("k8s-metrics's concern touched proxmox-pve's domain"), context);
        assertTrue(context.contains("I have no host API tool"), context);
        assertEquals("I have no host API tool, so I cannot check this.",
                ThreadRebuilder.build(CoordinatorStateReducer.reduce(forThread(THREAD))).recheck.history().get(0)
                        .answer(), "a restarted coordinator rebuilds the stated reason");
    }

    @Test
    void aConcernNamingNoDomainReconvenesNobody() throws Exception {
        toEvaluation();

        concern(METRICS, CONCERN, "[]");
        send(THREAD, WORKLOADS, "concern", "unrelated", "{\"signal\":\"concern\"}");

        assertTrue(reengagements().isEmpty());
        assertFalse(state().recheck.inProgress());
    }

    @Test
    void aDomainNobodyDeclaresReconvenesNobody() throws Exception {
        toEvaluation();
        concern(METRICS, CONCERN, domains("cryptography"));
        assertTrue(reengagements().isEmpty());
    }

    @Test
    void anOwnerThatAlreadyWeighedInIsNotReconvened() throws Exception {
        toEvaluation();
        send(THREAD, WORKLOADS, "agree", "no workload is pending", null);

        concern(METRICS, "needs workload data", domains("workloads"));

        assertTrue(reengagements().isEmpty(), "workloads agreed; it is not on the sidelines");
    }

    @Test
    void anOwnerNeverEngagedIsReconvenedToo() throws Exception {
        toEvaluation();

        concern(METRICS, "needs workload data", domains("workloads"));

        assertEquals(List.of(WORKLOADS), reengagements().stream().map(RecordedBody::owner).toList());
    }

    @Test
    void anAgentIsNeverReconvenedForItsOwnConcern() throws Exception {
        toEvaluation();

        concern(PROXMOX, "my own check needs more than I have", domains("Proxmox VE"));

        assertTrue(reengagements().isEmpty());
    }

    @Test
    void anOwnerIsReconvenedOncePerThread() throws Exception {
        toEvaluation();
        concern(METRICS, CONCERN, domains("Proxmox"));
        var id = reengagements().get(0).id();
        send(THREAD, PROXMOX, "stand_aside", "no host tool", "{\"answers\":\"" + id + "\"}");

        concern(WORKLOADS, "still needs the host", domains("Proxmox"));

        assertEquals(1, reengagements().size(), "the owner already answered once");
    }

    @Test
    void theThreadReconvenesAtMostThreeOwners() throws Exception {
        toEvaluation();

        concern(METRICS, "needs the edge", domains("edge"));

        assertEquals(List.of("edge-a", "edge-b", "edge-c"), reengagements().stream().map(RecordedBody::owner).toList(),
                "four own the domain; the cap is " + Reengagement.MAX_PER_THREAD);
        assertEquals(Reengagement.MAX_PER_THREAD, state().recheck.reengagements());
    }

    @Test
    void anOwnersAnswerNamingDomainsReconvenesNobodyMore() throws Exception {
        toEvaluation();
        concern(METRICS, CONCERN, domains("Proxmox"));
        var id = reengagements().get(0).id();

        send(THREAD, PROXMOX, "concern", "this needs the workloads view as well",
                "{\"signal\":\"concern\",\"signalDomains\":[\"workloads\"],\"answers\":\"" + id + "\"}");

        assertEquals(1, reengagements().size(), "an answer does not start another re-engagement");
    }

    @Test
    void aConcernThatStartsARecheckDoesNotAlsoReconveneThatAgent() throws Exception {
        toEvaluation();

        send(THREAD, METRICS, "question", CONCERN, "{\"signal\":\"question\",\"signalKind\":\"concern\","
                + "\"signalTo\":\"" + PROXMOX + "\",\"signalStatement\":\"" + CONCERN + "\","
                + "\"signalDoubted\":\"" + CLAIM + "\",\"signalContradiction\":\"" + EVIDENCE + "\","
                + "\"signalDomains\":[\"Proxmox\",\"workloads\"]}");

        var asked = publishedOfType("question_asked");
        assertEquals(2, asked.size());
        assertFalse(asked.get(0).body().path("metadata").path("reengaged").asBoolean(false),
                "the addressed agent gets the recheck");
        assertEquals(PROXMOX, asked.get(0).body().path("metadata").path("innerCircle").path(0).asText());
        assertEquals(List.of(WORKLOADS), reengagements().stream().map(RecordedBody::owner).toList(),
                "only the other owner is re-convened; the addressed one is asked once");
        agreesNow(THREAD, "a recheck and a re-engagement in the log");
    }

    @Test
    void anOwnerThatMissesItsDeadlineLeavesNoConcernAndTheThreadMovesOn() throws Exception {
        toEvaluation();
        when(triageModel.timeoutSeconds()).thenReturn(-1);
        concern(METRICS, CONCERN, domains("Proxmox"));

        checkWithoutSettling();

        assertFalse(state().recheck.inProgress(), "the deadline is the safety net that ends the wait");
        assertEquals(1, state().concernSignals.size(), "no second concern is made of the missed answer");
        assertEquals("failure", events("question_answered").get(0).data().path("signal").asText());
        agreesNow(THREAD, "a missed re-engagement in the log");
        var context = DiscussionOrchestrator.buildSignalContext(state(), 0, resumesJson());
        assertTrue(context.contains("proxmox-pve did not answer"), context);
    }

    @Test
    void aRestartedCoordinatorRebuildsTheOpenReengagement() throws Exception {
        toEvaluation();
        concern(METRICS, CONCERN, domains("Proxmox"));

        var rebuilt = ThreadRebuilder.build(CoordinatorStateReducer.reduce(forThread(THREAD)));

        assertTrue(rebuilt.recheck.inProgress(), "in progress");
        assertTrue(rebuilt.recheck.awaitsAnswerFrom(PROXMOX), "awaits");
        assertEquals(1, rebuilt.recheck.reengagements());
        assertTrue(rebuilt.recheck.reengaged(PROXMOX), "an owner re-engaged before the restart is not again");
        assertTrue(CoordinatorStateReducer.reduce(forThread(THREAD)).pending.containsKey(PROXMOX),
                "the owner is pending in the log, so a restart re-arms its deadline");
    }

    @Test
    void theOwnersAnswerWidensWhoReviewsAndTheReviewSkipDecisionSeesIt() throws Exception {
        toEvaluation("\"k8s-metrics\"");
        var analysts = Set.of(ANALYST, PVE_REVIEWER);
        assertFalse(orchestrator.reviewPlan(state(), analysts).circle().contains(PVE_REVIEWER),
                "before it, nothing touches the Proxmox reviewer's domain");

        concern(METRICS, CONCERN, domains("Proxmox"));
        send(THREAD, PROXMOX, "agree", ANSWER, "{\"answers\":\"" + reengagements().get(0).id() + "\"}");

        var plan = orchestrator.reviewPlan(state(), analysts);
        assertTrue(plan.circle().contains(PVE_REVIEWER), "the owner now gathered data: " + plan);
        assertFalse(DiscussionOrchestrator.nobodyRelevant(plan));
    }

    @Test
    void anAnsweredReengagementRoundTripsThroughTheLog() throws Exception {
        toEvaluation();
        concern(METRICS, CONCERN, domains("Proxmox"));
        var id = reengagements().get(0).id();
        var before = CoordinatorStateReducer.reduce(forThread(THREAD));
        assertFalse(before.pending.containsKey(METRICS), "the asker's turn is its own signal");

        send(THREAD, PROXMOX, "stand_aside", ANSWER, "{\"answers\":\"" + id + "\"}");

        var rebuilt = ThreadRebuilder.build(CoordinatorStateReducer.reduce(forThread(THREAD)));
        assertEquals(ANSWER, rebuilt.recheck.history().get(0).answer(), "the answer text survives");
        assertTrue(rebuilt.recheck.history().get(0).reengaged());
        assertFalse(rebuilt.recheck.inProgress());
        assertTrue(rebuilt.recheck.reengaged(PROXMOX), "an owner that answered is not re-engaged again");
        assertEquals(null, rebuilt.recheck.reengage("t/0", METRICS, PROXMOX, "again", 3));
        var after = CoordinatorStateReducer.reduce(forThread(THREAD));
        assertFalse(after.pending.containsKey(METRICS), "the asker's pending state is untouched");
        assertFalse(after.pending.containsKey(PROXMOX), "the owner's signal ended its wait");
        assertTrue(after.concern.containsKey(METRICS), "the asker's concern still stands");
        agreesNow(THREAD, "the answered re-engagement in the log");
    }

    @Test
    void anOwnerThatFailsToAnswerRoundTripsThroughTheLog() throws Exception {
        toEvaluation();
        concern(METRICS, CONCERN, domains("Proxmox"));
        var id = reengagements().get(0).id();

        send(THREAD, PROXMOX, "failure", "model server down", "{\"answers\":\"" + id + "\"}");

        assertFalse(state().recheck.inProgress());
        assertEquals(1, state().concernSignals.size(), "the failed answer makes no concern of the asker's");
        var rebuilt = ThreadRebuilder.build(CoordinatorStateReducer.reduce(forThread(THREAD)));
        assertFalse(rebuilt.recheck.inProgress());
        assertTrue(rebuilt.recheck.reengaged(PROXMOX), "a failed owner is not re-engaged again");
        assertEquals(1, rebuilt.concernSignals.size(), "no concern is made of it after a restart either");
        assertFalse(CoordinatorStateReducer.reduce(forThread(THREAD)).pending.containsKey(METRICS));
        agreesNow(THREAD, "the failed re-engagement in the log");
    }

    @Test
    void aFailedReconvenedAgentIsAnExtraRoundThatChangedNothing() throws Exception {
        toEvaluation();
        concern(METRICS, CONCERN, domains("Proxmox"));
        var id = reengagements().get(0).id();

        send(THREAD, PROXMOX, "failure", "model server down", "{\"answers\":\"" + id + "\"}");

        assertEquals(1, state().recheck.extraRounds());
        assertEquals(0, state().recheck.extraRoundsChanged(), "a failure is a failure, not a changed answer");
        assertTrue(state().failureSignals.containsKey(PROXMOX), "failure stays a first-class signal");
        var rebuilt = ThreadRebuilder.build(CoordinatorStateReducer.reduce(forThread(THREAD)));
        assertEquals(1, rebuilt.recheck.extraRounds(), "the count survives a restart");
        assertEquals(0, rebuilt.recheck.extraRoundsChanged());
    }

    @Test
    void anOwnerThatAgreesIsAnExtraRoundThatChangedNothingAndOneThatObjectsChangedTheAnswer() throws Exception {
        toEvaluation("\"k8s-metrics\",\"proxmox-pve\",\"k8s-workloads\"");
        send(THREAD, PROXMOX, "stand_aside", "", null);
        concern(METRICS, CONCERN, domains("Proxmox"));
        send(THREAD, PROXMOX, "agree", ANSWER, "{\"answers\":\"" + reengagements().get(0).id() + "\"}");
        assertEquals(1, state().recheck.extraRounds());
        assertEquals(0, state().recheck.extraRoundsChanged(), "agreeing leaves the finding as it was");

        var rebuiltAfterAgree = ThreadRebuilder.build(CoordinatorStateReducer.reduce(forThread(THREAD)));
        assertEquals(1, rebuiltAfterAgree.recheck.extraRounds());
    }

    @Test
    void anOwnerThatRaisesAConcernChangedTheAnswerAndTheCountsReachTheCloseAndTheLog() throws Exception {
        toEvaluation();
        concern(METRICS, CONCERN, domains("Proxmox"));
        send(THREAD, PROXMOX, "concern", "the passthrough is not bound",
                "{\"signal\":\"concern\",\"answers\":\"" + reengagements().get(0).id() + "\"}");

        assertEquals(1, state().recheck.extraRounds());
        assertEquals(1, state().recheck.extraRoundsChanged());
        var rebuilt = ThreadRebuilder.build(CoordinatorStateReducer.reduce(forThread(THREAD)));
        assertEquals(1, rebuilt.recheck.extraRoundsChanged(), "the changed round is in the log");

        orchestrator.publishThreadClose(THREAD, "general");
        var close = publishedOfType("thread_close").get(0).body().path("metadata");
        assertEquals(1, close.path("extraRounds").asInt(-1));
        assertEquals(1, close.path("extraRoundsChanged").asInt(-1));
    }

    @Test
    void aConcernWithoutAClaimReconvenesNobodyAndCountsNoRound() throws Exception {
        toEvaluation();
        send(THREAD, METRICS, "concern", CONCERN, "{\"signal\":\"concern\",\"signalKind\":\"concern\","
                + "\"signalDomains\":" + domains("Proxmox") + "}");

        assertTrue(reengagements().isEmpty());
        assertEquals(0, state().recheck.extraRounds());
        assertTrue(state().concernSignals.containsKey(METRICS), "the note reaches the synthesis");
    }

    @Test
    void aReengagementOpenedInReviewHoldsTheReviewAndTheThreadClosesCleanly() throws Exception {
        toEvaluation("\"k8s-metrics\",\"k8s-workloads\"");
        send(THREAD, METRICS, "agree", "GPU 40 percent", null);
        send(THREAD, WORKLOADS, "agree", "no workload is pending", null);
        settle(THREAD, EVALUATION_TO_REVIEW);
        assertEquals(DiscussionOrchestrator.Phase.REVIEW, state().phase);

        concern(ANALYST, "the passthrough cannot be verified without the hypervisor", domains("Proxmox"));

        var relayed = reengagements();
        assertEquals(List.of(PROXMOX, PVE_REVIEWER), relayed.stream().map(RecordedBody::owner).toList(),
                "in REVIEW the analyst that owns the domain is re-convened too");
        checkWithoutSettling();
        assertEquals(DiscussionOrchestrator.Phase.REVIEW, state().phase, "the review waits for the owner");

        send(THREAD, PROXMOX, "agree", ANSWER, "{\"answers\":\"" + relayed.get(0).id() + "\"}");
        assertTrue(state().recheck.inProgress(), "one owner is still owed");
        send(THREAD, PVE_REVIEWER, "agree", "nothing to add", "{\"answers\":\"" + relayed.get(1).id() + "\"}");
        assertFalse(state().recheck.inProgress());
        settle(THREAD, REVIEW_TO_SYNTHESIS);

        await(() -> state().phase == DiscussionOrchestrator.Phase.CLOSED, "the thread did not close: " + timeline);
        await(() -> !synthesisPrompts.isEmpty(), "no synthesis ran: " + timeline);
        assertTrue(synthesisPrompts.get(0).contains("concern touched proxmox-pve's domain"), synthesisPrompts.get(0));
    }

    @Test
    void theOwnersAndTheCapSurviveAReopenedThread() throws Exception {
        toEvaluation();
        concern(METRICS, CONCERN, domains("Proxmox"));
        var id = reengagements().get(0).id();
        send(THREAD, PROXMOX, "stand_aside", "no host tool", "{\"answers\":\"" + id + "\"}");

        state().recheck.reset();

        concern(WORKLOADS, "still needs the host", domains("Proxmox"));
        assertEquals(1, reengagements().size(), "re-engagement is once per owner per thread, not per turn");
        assertEquals(1, state().recheck.reengagements());
    }
}
