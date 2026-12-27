package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.modelserver.NoFitException;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.networknt.schema.InputFormat;
import com.networknt.schema.Schema;
import com.networknt.schema.SchemaLocation;
import com.networknt.schema.SchemaRegistry;
import com.networknt.schema.SpecificationVersion;
import io.micrometer.core.instrument.simple.SimpleMeterRegistry;
import io.nats.client.Connection;
import org.junit.jupiter.api.BeforeAll;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Instant;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.stream.Stream;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.times;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/**
 * Validates what agent-runtime writes on the bus against the published bus contract,
 * the JSON Schema files in operator/pkg/bus/schema: every message must match its
 * schema, and every field it carries must be one the schema declares.
 */
class BusContractTest {

    private static final Path SCHEMA_DIR = Path.of("..", "operator", "pkg", "bus", "schema");
    private static final String BASE = "https://kubemoot.test/bus/";
    private static final String MESSAGE = "discussion-message.json";
    private static final String METADATA = "discussion-metadata.json";
    private static final String SUBJECT = "kubemoot.discuss.ns-a.nocrew.general.t1";
    private static final String MODEL = "qwen3:14b";
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private static SchemaRegistry registry;

    @BeforeAll
    static void loadSchemas() throws IOException {
        Map<String, String> schemas = new HashMap<>();
        try (Stream<Path> files = Files.list(SCHEMA_DIR)) {
            for (Path f : files.filter(p -> p.toString().endsWith(".json")).toList()) {
                schemas.put(BASE + f.getFileName(), Files.readString(f));
            }
        }
        registry = SchemaRegistry.withDefaultDialect(SpecificationVersion.DRAFT_7, b -> b.schemas(schemas));
    }

    @Test
    void capacitySignalsMatchTheContract() throws Exception {
        var conn = mock(Connection.class);
        var wait = subscriber(conn, mock(ChatService.class)).new ThreadCapacityWait(SUBJECT, "t1");

        wait.onWaiting(MODEL);
        wait.onCapacity(MODEL);

        var payloads = ArgumentCaptor.forClass(byte[].class);
        verify(conn, times(2)).publish(anyString(), payloads.capture());
        for (byte[] payload : payloads.getAllValues()) {
            assertConforms(MESSAGE, MAPPER.readTree(payload));
        }
    }

    @Test
    void aCapacityStandAsideMatchesTheContract() throws Exception {
        var conn = mock(Connection.class);
        var chat = mock(ChatService.class);
        when(chat.getToolNames()).thenReturn(List.of());
        when(chat.triageChatWithTokens(anyString(), anyString())).thenThrow(NoFitException.promptTooLarge("m:8b", "too long"));

        subscriber(conn, chat).runTriage(SUBJECT, "t1", "conversation", "4090", ai.kubemoot.agent.util.Stopwatch.start());

        var payload = ArgumentCaptor.forClass(byte[].class);
        verify(conn).publish(anyString(), payload.capture());
        JsonNode msg = MAPPER.readTree(payload.getValue());
        assertEquals("stand_aside", msg.path("messageType").asText());
        assertConforms(MESSAGE, msg);
    }

    @Test
    void aFindingNamingTheModelsItsCallsRanOnMatchesTheContract() throws Exception {
        var conn = mock(Connection.class);
        var result = new ChatService.ChatResult("c", "finding", MODEL, "t1", 10, 5, "server-b", "warm",
                List.of(), List.of(new ai.kubemoot.agent.chat.ModelUse("other:32b", "server-a"),
                        new ai.kubemoot.agent.chat.ModelUse(MODEL, "server-b")));

        subscriber(conn, mock(ChatService.class)).classifyAndPublishResult(SUBJECT, "t1", result,
                new DiscussionSubscriber.SignalTiming(100, 1, 10, 5), "4090");

        var payload = ArgumentCaptor.forClass(byte[].class);
        verify(conn).publish(anyString(), payload.capture());
        JsonNode msg = MAPPER.readTree(payload.getValue());
        assertEquals(2, msg.path("metadata").path("modelsUsed").size());
        assertTrue(Set.of("gather", "calculate", "review", "answer").contains(msg.path("metadata").path("work").asText()),
                "a finding says the kind of work it did");
        assertConforms(MESSAGE, msg);
    }

    private static ChatService.ChatResult findingOn(String model) {
        return new ChatService.ChatResult("c", "finding", model, "t1", 10, 5, "server-b", "warm",
                List.of(), List.of(new ai.kubemoot.agent.chat.ModelUse(model, "server-b")));
    }

    private static List<JsonNode> publishedBy(Connection conn, int count) throws IOException {
        var payloads = ArgumentCaptor.forClass(byte[].class);
        verify(conn, times(count)).publish(anyString(), payloads.capture());
        var out = new java.util.ArrayList<JsonNode>();
        for (byte[] p : payloads.getAllValues()) {
            out.add(MAPPER.readTree(p));
        }
        return out;
    }

    @Test
    void aTurnOnAModelLackingAnAskedCapabilityPutsOneNoticeOnTheTableBeforeItsFinding() throws Exception {
        var conn = mock(Connection.class);
        var chat = mock(ChatService.class);
        when(chat.unmetCapabilitiesOf(MODEL)).thenReturn(List.of("reasoning"));
        var subscriber = subscriber(conn, chat);
        var timing = new DiscussionSubscriber.SignalTiming(100, 1, 10, 5);

        subscriber.classifyAndPublishResult(SUBJECT, "t1", findingOn(MODEL), timing, "4090");
        subscriber.classifyAndPublishResult(SUBJECT, "t1", findingOn(MODEL), timing, "4090");

        var sent = publishedBy(conn, 3);
        JsonNode notice = sent.get(0);
        assertEquals("notice", notice.path("messageType").asText());
        assertEquals("kubemoot", notice.path("agentName").asText(), "from the platform, not an agent");
        assertEquals("The capability test-agent asked for (reasoning) could not be matched by the accelerators "
                + "available in the cluster. Its work ran on a lesser model (" + MODEL + "), so quality may be "
                + "lower and it may take longer.", notice.path("content").asText());
        assertEquals("test-agent", notice.path("metadata").path("noticeAbout").asText());
        assertEquals("reasoning", notice.path("metadata").path("unmetCapabilities").get(0).asText());
        assertConforms(MESSAGE, notice);
        assertEquals("agree", sent.get(1).path("messageType").asText());
        assertEquals("agree", sent.get(2).path("messageType").asText(), "the second turn adds no second notice");
    }

    @Test
    void aTurnOnAnotherDegradedModelIsNoticedAgainAndAMetTurnIsNever() throws Exception {
        var conn = mock(Connection.class);
        var chat = mock(ChatService.class);
        when(chat.unmetCapabilitiesOf(MODEL)).thenReturn(List.of("tool-calling"));
        when(chat.unmetCapabilitiesOf("small:4b")).thenReturn(List.of("tool-calling"));
        var subscriber = subscriber(conn, chat);
        var timing = new DiscussionSubscriber.SignalTiming(100, 1, 10, 5);

        subscriber.classifyAndPublishResult(SUBJECT, "t1", findingOn(MODEL), timing, "4090");
        subscriber.classifyAndPublishResult(SUBJECT, "t1", findingOn("small:4b"), timing, "4090");
        subscriber.classifyAndPublishResult(SUBJECT, "t1", findingOn("met:32b"), timing, "4090");

        var sent = publishedBy(conn, 5);
        assertEquals(List.of("notice", "agree", "notice", "agree", "agree"),
                sent.stream().map(m -> m.path("messageType").asText()).toList());
        assertTrue(sent.get(0).path("content").asText().endsWith("unverified."), "tool-calling adds the unverified note");
        assertTrue(sent.get(2).path("content").asText().contains("small:4b"));
    }

    @Test
    void aNoticeThatFailedToPublishIsTriedAgainWithTheNextTurnAndNeverStopsTheFinding() throws Exception {
        var conn = mock(Connection.class);
        var chat = mock(ChatService.class);
        when(chat.unmetCapabilitiesOf(MODEL)).thenReturn(List.of("reasoning"));
        org.mockito.Mockito.doThrow(new IllegalStateException("bus down")).doNothing().when(conn)
                .publish(anyString(), org.mockito.ArgumentMatchers.any(byte[].class));
        var subscriber = subscriber(conn, chat);
        var timing = new DiscussionSubscriber.SignalTiming(100, 1, 10, 5);

        subscriber.classifyAndPublishResult(SUBJECT, "t1", findingOn(MODEL), timing, "4090");
        subscriber.classifyAndPublishResult(SUBJECT, "t1", findingOn(MODEL), timing, "4090");

        assertEquals(List.of("notice", "agree", "notice", "agree"),
                publishedBy(conn, 4).stream().map(m -> m.path("messageType").asText()).toList());
    }

    @Test
    void aSignalThatDoesNotEndATurnWithRanCallsPutsNoNoticeOnTheTable() throws Exception {
        var conn = mock(Connection.class);
        var chat = mock(ChatService.class);
        when(chat.unmetCapabilitiesOf(MODEL)).thenReturn(List.of("reasoning"));
        var subscriber = subscriber(conn, chat);
        var capacity = subscriber.new ThreadCapacityWait(SUBJECT, "t1");

        capacity.onWaiting(MODEL);

        assertEquals(List.of("waiting"), publishedBy(conn, 1).stream().map(m -> m.path("messageType").asText()).toList());
    }

    @Test
    void aTurnThatLacksNothingPutsNoNoticeOnTheTable() throws Exception {
        var conn = mock(Connection.class);
        subscriber(conn, mock(ChatService.class)).classifyAndPublishResult(SUBJECT, "t1", findingOn(MODEL),
                new DiscussionSubscriber.SignalTiming(100, 1, 10, 5), "4090");
        assertEquals(List.of("agree"), publishedBy(conn, 1).stream().map(m -> m.path("messageType").asText()).toList());
    }

    @Test
    void aHeartbeatMatchesTheContract() throws Exception {
        var service = new AgentHeartbeatService(mock(NatsConnectionProvider.class),
                mock(AgentProperties.class));
        Instant now = Instant.parse("2026-10-15T12:00:00.123456789Z");

        for (Instant lastInference : new Instant[] {null, now}) {
            String json = service.buildHeartbeatJson("pilot-k8s", now, true, false, MODEL, lastInference, 60);
            // ollama is true unless the agent's most recent model call failed (observed, never probed); both values conform.
            assertConforms("agent-heartbeat.json", MAPPER.readTree(json));
        }
    }

    @Test
    void aHeartbeatWithContextFiguresMatchesTheContract() throws Exception {
        var service = new AgentHeartbeatService(mock(NatsConnectionProvider.class), mock(AgentProperties.class));
        Instant now = Instant.parse("2026-12-08T12:00:00.123456789Z");
        var withTokens = new ai.kubemoot.agent.context.ContextMeter.Snapshot(3120, 18455, 12, List.of(
                new ai.kubemoot.agent.context.ContextMeter.ModelTokens("qwen3:14b", 5210, 4987, 8)));
        var noTokens = new ai.kubemoot.agent.context.ContextMeter.Snapshot(2874, 0, 0, List.of());

        for (var context : List.of(withTokens, noTokens)) {
            String json = service.buildHeartbeatJson(new AgentHeartbeatService.Beat("pilot-k8s", now, true, true, MODEL, now, 60), context);
            assertConforms("agent-heartbeat.json", MAPPER.readTree(json));
        }
    }

    @Test
    void aModelLifecycleRequestMatchesTheContract() throws Exception {
        var conn = mock(io.nats.client.Connection.class);
        var nats = mock(NatsLink.class);
        when(nats.getConnection()).thenReturn(conn);
        var lifecycle = new ai.kubemoot.agent.modelserver.NatsModelLifecycle(nats, MAPPER, "pilot-k8s");
        var sent = org.mockito.ArgumentCaptor.forClass(byte[].class);

        lifecycle.ready("vllm-rig0", MODEL);
        lifecycle.release("vllm-rig0", MODEL);

        verify(conn, org.mockito.Mockito.times(2)).requestWithTimeout(org.mockito.ArgumentMatchers.anyString(), sent.capture(),
                org.mockito.ArgumentMatchers.any(java.time.Duration.class));
        for (byte[] body : sent.getAllValues()) {
            assertConforms("model-lifecycle-request.json", MAPPER.readTree(body));
        }
    }

    @Test
    void aModelLifecycleReplyTheRuntimeReadsMatchesTheContract() throws Exception {
        String ok = "{\"ok\":true,\"state\":\"awake\",\"switchMs\":1200}";
        String refused = "{\"ok\":false,\"error\":\"no vLLM server serves model m\"}";
        assertConforms("model-lifecycle-reply.json", MAPPER.readTree(ok));
        assertConforms("model-lifecycle-reply.json", MAPPER.readTree(refused));
    }

    @Test
    void aSchedulerPerformanceEntryMatchesTheContract() throws Exception {
        var bucket = new ai.kubemoot.agent.modelserver.InMemoryKv();
        var props = mock(AgentProperties.class);
        when(props.agentName()).thenReturn("pilot-k8s");
        when(props.namespace()).thenReturn(java.util.Optional.of("crew-homelab-pilot"));
        var history = ai.kubemoot.agent.modelserver.PerformanceHistoryFixtures.direct(
                bucket.server(ai.kubemoot.agent.modelserver.PerformanceHistory.BUCKET), MAPPER, props);
        long unknown = ai.kubemoot.agent.modelserver.CallObservation.UNKNOWN;
        history.observe(new ai.kubemoot.agent.modelserver.CallObservation("ollama-gpu", MODEL,
                ai.kubemoot.agent.modelserver.CallObservation.KIND_TOOL_TURN, true, true, 4_000, 200, 9_000,
                unknown, unknown, unknown, 2, 1_791_000_000_000L));
        history.recordWait("ollama-gpu", MODEL, 12_000);
        history.observe(new ai.kubemoot.agent.modelserver.CallObservation("ollama-gpu", MODEL,
                ai.kubemoot.agent.modelserver.CallObservation.KIND_SIMPLE, true, false, 4_000, 200, 9_000,
                unknown, unknown, unknown, 2, 1_791_000_010_000L, 2_500), placedCall());

        assertEquals(1, bucket.data.size());
        assertConforms("scheduler-performance.json", MAPPER.readTree(bucket.data.values().iterator().next()));
    }

    /** A placed call that has run: shadow-placed, one alternative with a prediction and one without. */
    private static ai.kubemoot.agent.modelserver.PlacedCall placedCall() {
        var decision = new ai.kubemoot.agent.modelserver.PlacementDecision("shadow",
                "warm, slot 1/2; learned policy would choose " + MODEL + "@ollama-cpu",
                List.of(new ai.kubemoot.agent.modelserver.PlacementDecision.Alternative("ollama-cpu", MODEL, true, true,
                                new ai.kubemoot.agent.modelserver.LearnedPlacement.Prediction(0, 0, 4, 60)),
                        new ai.kubemoot.agent.modelserver.PlacementDecision.Alternative("rig", "other-model", false,
                                false, null)),
                new ai.kubemoot.agent.modelserver.LearnedPlacement.Prediction(0.5, 2.0, 1.0, 3.0));
        var call = new ai.kubemoot.agent.modelserver.PlacedCall("ollama-gpu", MODEL, decision);
        call.waited(1_200);
        call.observe(new ai.kubemoot.agent.modelserver.CallObservation("ollama-gpu", MODEL,
                ai.kubemoot.agent.modelserver.CallObservation.KIND_SIMPLE, true, true, 800, 120, 8_000, -1, -1, -1, 1,
                1_791_000_000_000L, 4_000));
        return call;
    }

    @Test
    void aSignalCarryingPlacedCallsMatchesTheContract() throws Exception {
        var signal = MAPPER.createObjectNode();
        signal.put("messageId", "m");
        signal.put("threadId", "t");
        signal.put("agentName", "pilot-k8s");
        signal.put("messageType", "agree");
        signal.put("content", "ok");
        var meta = signal.putObject("metadata");
        meta.put("signal", "agree");
        meta.putArray("placementCalls").add(MAPPER.valueToTree(placedCall().snapshot(true)));
        assertConforms(MESSAGE, signal);
    }

    @Test
    void aReceiptListingPlacedCallsMatchesTheContract() throws Exception {
        var r = DiscussionReceiptTest.fullThread();
        var agentSignal = MAPPER.createObjectNode();
        agentSignal.putObject("metadata").putArray("placementCalls")
                .add(MAPPER.valueToTree(placedCall().snapshot(true)));
        r.observe("pve", "agree", agentSignal, Instant.parse("2026-10-16T04:03:00Z"));
        var coordinatorCall = (com.fasterxml.jackson.databind.node.ObjectNode) MAPPER.valueToTree(
                placedCall().snapshot(true));
        coordinatorCall.put("agent", "homelab-coordinator");
        coordinatorCall.put("phase", "synthesis");
        r.recordCall(coordinatorCall);

        var receipt = r.build(MAPPER, Instant.parse("2026-10-16T04:03:37Z"), 2, 11_170, 2_108);
        assertEquals(2, receipt.path("calls").size());
        var close = MAPPER.createObjectNode();
        close.put("messageId", "m");
        close.put("threadId", "t");
        close.put("agentName", "homelab-coordinator");
        close.put("messageType", "thread_close");
        close.put("content", "");
        close.putObject("metadata").set("receipt", receipt);
        assertConforms(MESSAGE, close);
    }

    @Test
    void everyCoordinatorEventMatchesTheContract() throws Exception {
        var log = new RecordingEventLog();
        var recorder = log.recorder();
        var s = new DiscussionOrchestrator.ThreadState("t1");
        s.crew = "crew";
        s.userQuery = "how many pods";
        s.primaryChannel = "general";
        s.innerCircle = new java.util.HashSet<>(List.of("metrics", "workloads"));
        s.selectedSkills = new java.util.HashSet<>(List.of("skill-a"));
        s.phaseRoster.set(PhaseRoster.of(List.of("metrics", "workloads")));
        s.pendingEvaluations.put("metrics", 1_000L);
        s.lastSignalReceived = Instant.parse("2026-10-31T12:00:00Z");
        var reasoning = new DiscussionOrchestrator.ReasoningResult(List.of("metrics"), "Check pods.",
                List.of("kubernetes"), 5, 100, 20);
        var outcome = new DiscussionOrchestrator.AdvisoryOutcome(List.of("kubernetes"), List.of(), "Check pods.", 5);

        recorder.opened(s, "request");
        recorder.phaseEntered(s, "thread_start");
        recorder.subcommitteeConvened(s, reasoning, outcome);
        recorder.advisoryFailed(s);
        recorder.answeredDirectly(s, reasoning);
        recorder.evaluationStarted(s);
        recorder.reviewStarted(s);
        for (String type : List.of("triaging", "evaluating", "waiting", "agree", "contribution", "concern", "block",
                "stand_aside", "decline", "failure")) {
            recorder.signalApplied(s, "metrics", type, MAPPER.readTree(
                    "{\"messageId\":\"m-" + type + "\",\"metadata\":{\"model\":\"m:14b\",\"reason\":\"model-too-large\","
                            + "\"failedTool\":\"pods_top\"}}"));
        }
        recorder.signalApplied(s, "metrics", "agree", MAPPER.readTree(
                "{\"messageId\":\"m-revised\",\"metadata\":{\"answers\":\"t1/0/q1\"}}"));
        var round = new RecheckState();
        var asked = round.ask("t1/0", "workloads", "metrics", "recheck the count?", 1, java.util.Set.of("metrics"));
        recorder.questionAsked(s, asked.question(), null, 4_000L);
        var refused = round.ask("t1/0", "workloads", "nobody", "and this?", 1, java.util.Set.of("metrics"));
        recorder.questionAsked(s, refused.question(), refused.refusal(), 0L);
        recorder.questionAnswered(s, round.answer(asked.question().id(), "metrics", "agree", "7 nodes"), 5_000L, "");
        var phase = round.refuse("t1/0", "workloads", "metrics", "late?", "", RecheckState.Refusal.PHASE);
        recorder.questionAsked(s, phase.question(), phase.refusal(), 0L);
        var failed = new RecheckState().ask("t1/9", "metrics", "workloads", "and yours?", 1,
                java.util.Set.of("workloads")).question();
        recorder.questionAnswered(s, failed.answered("failure", "x"), 0L, "workloads could not recheck");
        recorder.wake(s, "metrics", "waking", 2_000L);
        recorder.wake(s, "metrics", "ready", 3_000L);
        recorder.timedOut(s, "workloads");
        recorder.settled(s, "roster_signalled");
        recorder.synthesisStarted(s);
        recorder.synthesisDone(s, "synthesized", "general", "Eleven pods.");
        recorder.closed(s, "synthesized", "general");
        recorder.reopened(s);

        assertEquals(14, log.events().stream().map(CoordinatorEvent::type).distinct().count(),
                "the script writes every event type");
        for (CoordinatorEvent event : log.events()) {
            assertConforms("coordinator-event.json", event.toJson(MAPPER));
        }
    }

    @Test
    void everySignalToolVerdictMatchesTheContract() throws Exception {
        var conn = mock(Connection.class);
        var sub = subscriber(conn, mock(ChatService.class));
        var result = new ChatService.ChatResult("c", "the finding", MODEL, "t1", 10, 5, "server-b", "warm");
        var kinds = List.of("agree", "concern", "question", "stand_aside", "tool_gap", "no_data", "block", "vote");

        for (String kind : kinds) {
            var call = new ai.kubemoot.agent.signal.SignalCall(kind, "question".equals(kind) ? "k8s-nodes" : "",
                    "the statement", "the reason", "ns/crew/t1/a/001-x");
            sub.classifyAndPublishResult(SUBJECT, "t1", result, new DiscussionSubscriber.SignalTiming(100, 1, 10, 5),
                    "4090", call);
        }

        var payloads = ArgumentCaptor.forClass(byte[].class);
        verify(conn, times(kinds.size())).publish(anyString(), payloads.capture());
        for (byte[] payload : payloads.getAllValues()) {
            assertConforms(MESSAGE, MAPPER.readTree(payload));
        }
    }

    @Test
    void aSubcommitteeMessageMatchesTheContract() throws Exception {
        var members = SubcommitteeLine.members(MAPPER, List.of("pve"), "[{\"name\":\"pve\",\"description\":\"Lists nodes.\"}]");
        var msg = MAPPER.createObjectNode();
        msg.put("messageId", "m");
        msg.put("threadId", "t");
        msg.put("agentName", "homelab-coordinator");
        msg.put("messageType", SubcommitteeLine.MESSAGE_TYPE);
        msg.put("content", SubcommitteeLine.content(members));
        msg.set("metadata", MAPPER.valueToTree(SubcommitteeLine.metadata(members)));
        assertConforms(MESSAGE, msg);
    }

    @Test
    void aThreadCloseCarryingAReceiptMatchesTheContract() throws Exception {
        var receipt = DiscussionReceiptTest.fullThread().build(MAPPER, Instant.parse("2026-10-16T04:03:37Z"),
                2, 11_170, 2_108);
        var close = MAPPER.createObjectNode();
        close.put("messageId", "m");
        close.put("threadId", "t");
        close.put("agentName", "homelab-coordinator");
        close.put("messageType", "thread_close");
        close.put("content", "");
        close.putObject("metadata").set("receipt", receipt);
        assertConforms(MESSAGE, close);
    }

    @Test
    void theContractRejectsWhatAWriterMustNotSend() throws Exception {
        JsonNode valid = MAPPER.readTree("""
                {"messageId": "m", "threadId": "t", "agentName": "a", "messageType": "agree",
                 "metadata": {"signal": "agree"}}""");
        assertConforms(MESSAGE, valid);

        JsonNode withBogus = MAPPER.readTree("""
                {"messageId": "m", "threadId": "t", "agentName": "a", "messageType": "agree",
                 "metadata": {"signal": "agree", "bogus": 1}}""");
        assertFalse(undeclared(MESSAGE, withBogus).isEmpty(), "an undeclared metadata field passed");

        JsonNode unknownType = MAPPER.readTree("""
                {"messageId": "m", "threadId": "t", "agentName": "a", "messageType": "shrug"}""");
        assertFalse(schema(MESSAGE).validate(unknownType.toString(), InputFormat.JSON).isEmpty(), "an unknown messageType passed");
    }

    private static Schema schema(String file) {
        return registry.getSchema(SchemaLocation.of(BASE + file));
    }

    /** Asserts that a discussion message another test captured matches the contract. */
    static void assertEventConforms(CoordinatorEvent event) throws IOException {
        if (registry == null) {
            loadSchemas();
        }
        assertConforms("coordinator-event.json", event.toJson(MAPPER));
    }

    static void assertMessageConforms(JsonNode node) throws IOException {
        if (registry == null) {
            loadSchemas();
        }
        assertConforms(MESSAGE, node);
    }

    /** Asserts that node matches the schema in file and carries only declared fields. */
    private static void assertConforms(String file, JsonNode node) throws IOException {
        var errors = schema(file).validate(node.toString(), InputFormat.JSON);
        assertTrue(errors.isEmpty(), file + ": " + errors + " in " + node);
        Set<String> extra = undeclared(file, node);
        assertTrue(extra.isEmpty(), file + ": undeclared fields " + extra + " in " + node);
    }

    /**
     * The fields of node that its schema does not declare: top-level fields against
     * the schema's properties, and for a discussion message its metadata fields
     * against the metadata schema.
     */
    private static Set<String> undeclared(String file, JsonNode node) throws IOException {
        Set<String> extra = new HashSet<>(fieldsOutside(node, declared(file)));
        if (MESSAGE.equals(file) && node.has("metadata")) {
            for (String f : fieldsOutside(node.get("metadata"), declared(METADATA))) {
                extra.add("metadata." + f);
            }
        }
        return extra;
    }

    private static Set<String> declared(String file) throws IOException {
        Set<String> names = new HashSet<>();
        MAPPER.readTree(SCHEMA_DIR.resolve(file).toFile()).path("properties").fieldNames().forEachRemaining(names::add);
        return names;
    }

    private static Set<String> fieldsOutside(JsonNode node, Set<String> declared) {
        Set<String> extra = new HashSet<>();
        for (Iterator<String> it = node.fieldNames(); it.hasNext(); ) {
            String f = it.next();
            if (!declared.contains(f)) {
                extra.add(f);
            }
        }
        return extra;
    }

    private static DiscussionSubscriber subscriber(Connection conn, ChatService chat) {
        var natsProvider = mock(NatsConnectionProvider.class);
        when(natsProvider.scope()).thenReturn(CrewScope.of("ns-a", null));
        when(natsProvider.getConnection()).thenReturn(conn);
        var metrics = new DiscussionMetrics(new SimpleMeterRegistry());
        return new DiscussionSubscriber(natsProvider, chat, metrics,
                DiscussionSubscriberHelpersTest.stubProperties("test-agent", "kubernetes", null, false));
    }
}
