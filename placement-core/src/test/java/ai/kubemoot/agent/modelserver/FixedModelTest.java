package ai.kubemoot.agent.modelserver;

import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.util.ArrayList;
import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * A server that serves a fixed model (the operator's swappable: false) is never woken, slept,
 * loaded or unloaded, offers only that model for placement, and is still scheduled as before.
 */
class FixedModelTest {

    private static final String PINNED = "qwen3:14b";
    private static final String OTHER = "qwen3:8b";

    private static ServerState server(String engine, String fixedModel) {
        return new ServerState("rig", "http://rig:8000", 4, 0, 0, List.of(PINNED, OTHER), true,
                "2026-10-19T00:00:00Z", 32_000L, Map.of(PINNED, 12_000L, OTHER, 6_000L), Map.of(), 0L, Map.of(),
                Map.of(), engine, Map.of(), 0, 0, 0.0, Map.of(), Map.of(PINNED, "awake", OTHER, "awake"),
                Map.of(), fixedModel);
    }

    private static ServerState parse(String extra) throws Exception {
        String json = "{\"name\":\"rig\",\"engine\":\"vllm\",\"ready\":true,\"loadedModels\":[\"" + PINNED
                + "\",\"" + OTHER + "\"]" + extra + "}";
        return ServerSelector.fromJson(new ObjectMapper().readTree(json));
    }

    private static final class RecordingLifecycle implements ModelLifecycle {
        final List<String> asked = new ArrayList<>();

        @Override
        public Reply ready(String server, String model) {
            asked.add("ready " + model);
            return new Reply(true, "awake", 0L, "");
        }

        @Override
        public Reply release(String server, String model) {
            asked.add("release " + model);
            return new Reply(true, "asleep", 0L, "");
        }
    }

    private static final class RecordingControl extends OllamaModelControl {
        final List<String> calls = new ArrayList<>();

        RecordingControl() {
            super(new ObjectMapper());
        }

        @Override
        public void startLoad(String endpoint, String model) {
            calls.add("load " + model);
        }

        @Override
        public boolean unload(String endpoint, String model) {
            calls.add("unload " + model);
            return true;
        }

        @Override
        public void keepResident(String endpoint, String model) {
            calls.add("keep " + model);
        }
    }

    @Test
    void theFixedModelIsReadFromThePublishedState() throws Exception {
        ServerState fixed = parse(",\"fixedModel\":\"" + PINNED + "\"");
        assertTrue(fixed.isFixed());
        assertEquals(PINNED, fixed.fixedModel());
        ServerState swapped = parse("");
        assertFalse(swapped.isFixed(), "an operator that publishes no fixed model swaps");
        assertNull(swapped.fixedModel());
    }

    @Test
    void onlyThePinnedModelIsOffered() {
        ServerState fixed = server("vllm", PINNED);
        assertTrue(fixed.offers(PINNED));
        assertFalse(fixed.offers(OTHER));
        assertTrue(fixed.hasModel(PINNED));
        assertFalse(fixed.hasModel(OTHER), "the server has it loaded, but a fixed server does not offer it");
        assertFalse(fixed.hasModelLoaded(OTHER));
        assertTrue(fixed.hasModelLoaded(PINNED));
    }

    @Test
    void aSwappableServerOffersEveryModel() {
        ServerState swapped = server("vllm", null);
        assertTrue(swapped.offers(OTHER) && swapped.hasModel(OTHER) && swapped.hasModelLoaded(PINNED));
        assertFalse(server("vllm", " ").isFixed());
    }

    @Test
    void onlyThePinnedModelIsACandidate() {
        ServerState fixed = server("vllm", PINNED);
        ServerSelector.LoadView load = ServerSelector.LoadView.of(p -> 0, p -> 0L, p -> 0.0, n -> false);
        assertEquals(1, ServerSelector.rankCandidates(List.of(fixed), PINNED, 9_000L, load, new StaticFitPredictor()).size());
        assertTrue(ServerSelector.rankCandidates(List.of(fixed), OTHER, 6_000L, load, new StaticFitPredictor()).isEmpty());
        assertTrue(ServerSelector.hasOrLoads(fixed, PINNED, java.util.Set.of()));
        assertFalse(ServerSelector.hasOrLoads(fixed, OTHER, java.util.Set.of(OTHER)),
                "not even a model a ticket says is loading there");
    }

    @Test
    void aSwappableServerIsStillACandidateForEveryModel() {
        ServerState swapped = server("vllm", null);
        ServerSelector.LoadView load = ServerSelector.LoadView.of(p -> 0, p -> 0L, p -> 0.0, n -> false);
        assertEquals(1, ServerSelector.rankCandidates(List.of(swapped), OTHER, 6_000L, load, new StaticFitPredictor()).size());
    }

    @Test
    void aFixedVllmServerIsNeverAskedToWakeOrSleep() {
        RecordingLifecycle operator = new RecordingLifecycle();
        ServerSelector selector = new ServerSelector(null, new ObjectMapper(), null, null, new OllamaDriver(new RecordingControl()));
        selector.useLifecycle(operator);
        ServerState fixed = server("vllm", PINNED);
        EngineDriver d = selector.driverFor(fixed);

        assertFalse(d.ensureReady(fixed, PINNED, "t1"));
        assertFalse(d.ensureReady(fixed, PINNED));
        d.warm(fixed, PINNED);
        d.warm(fixed, PINNED, "t1");
        d.warm(fixed.endpoint(), PINNED);
        assertFalse(d.release(fixed, PINNED));
        assertFalse(d.release(fixed.endpoint(), PINNED));
        assertFalse(d.canRelease(), "no eviction is ever planned on a fixed server");
        assertTrue(operator.asked.isEmpty(), "the operator was asked: " + operator.asked);
    }

    @Test
    void aFixedOllamaServerIsNeverLoadedOrUnloaded() {
        RecordingControl control = new RecordingControl();
        ServerSelector selector = new ServerSelector(null, new ObjectMapper(), null, null, new OllamaDriver(control));
        ServerState fixed = server("ollama", PINNED);
        EngineDriver d = selector.driverFor(fixed);
        d.warm(fixed, PINNED);
        assertFalse(d.release(fixed, PINNED));
        assertFalse(d.release(fixed.endpoint(), PINNED));
        assertTrue(control.calls.isEmpty(), "Ollama was asked to load or unload: " + control.calls);
    }

    @Test
    void aSwappableServerStillWakesAndSleepsThroughTheOperator() {
        RecordingLifecycle operator = new RecordingLifecycle();
        ServerSelector selector = new ServerSelector(null, new ObjectMapper(), null, null, new OllamaDriver(new RecordingControl()));
        selector.useLifecycle(operator);
        ServerState swapped = server("vllm", null);
        EngineDriver d = selector.driverFor(swapped);
        assertTrue(d.ensureReady(swapped, OTHER));
        assertTrue(d.release(swapped, OTHER));
        assertEquals(List.of("ready " + OTHER, "release " + OTHER), operator.asked);
        assertTrue(d.canRelease());
    }

    @Test
    void aFixedServerStillAnswersCapacityQuestionsOfItsEngine() {
        ServerSelector selector = new ServerSelector(null, new ObjectMapper(), null, null, new OllamaDriver(new RecordingControl()));
        ServerState fixed = server("ollama", PINNED);
        EngineDriver d = selector.driverFor(fixed);
        assertEquals(selector.driver().costProfile(), d.costProfile());
        assertEquals(selector.driver().hasFreeCapacity(fixed, 0), d.hasFreeCapacity(fixed, 0));
        assertEquals(selector.driver().hasFreeCapacity(fixed, 9), d.hasFreeCapacity(fixed, 9));
    }

    private static List<String> callsAfterOneCallOn(ServerState state, String model) {
        RecordingControl control = new RecordingControl();
        ServerSelector selector = new ServerSelector(null, new ObjectMapper(), null, null, new OllamaDriver(control));
        selector.useStatesForTest(List.of(state));
        selector.recordCallOutcome(state.name(), model, 500L, true);
        return control.calls;
    }

    @Test
    void everyCallOnAFixedOllamaServerKeepsItsModelResident() {
        assertEquals(List.of("keep " + PINNED), callsAfterOneCallOn(server("ollama", PINNED), PINNED),
                "the chat call reset the expiry, so keep_alive -1 is sent again");
    }

    @Test
    void aFailedCallOnAFixedOllamaServerKeepsItResidentToo() {
        RecordingControl control = new RecordingControl();
        ServerSelector selector = new ServerSelector(null, new ObjectMapper(), null, null, new OllamaDriver(control));
        selector.useStatesForTest(List.of(server("ollama", PINNED)));
        selector.recordCallOutcome("rig", PINNED, 500L, false);
        assertEquals(List.of("keep " + PINNED), control.calls);
    }

    @Test
    void aCallOnASwappableOllamaServerSendsNoKeepAlive() {
        assertTrue(callsAfterOneCallOn(server("ollama", null), PINNED).isEmpty());
    }

    @Test
    void aCallOnAFixedVllmServerSendsNoKeepAlive() {
        assertTrue(callsAfterOneCallOn(server("vllm", PINNED), PINNED).isEmpty(),
                "a woken vLLM model stays awake: nothing resets it");
    }

    @Test
    void aCallForAModelTheFixedServerDoesNotOfferSendsNothing() {
        assertTrue(callsAfterOneCallOn(server("ollama", PINNED), OTHER).isEmpty());
    }

    @Test
    void theKeepAliveRequestCarriesMinusOneAndNothingElseDoes() throws Exception {
        OllamaModelControl control = new OllamaModelControl(new ObjectMapper());
        assertEquals("{\"model\":\"m\",\"keep_alive\":-1}", control.body("m", -1));
        assertEquals("{\"model\":\"m\",\"keep_alive\":0}", control.body("m", true));
        assertEquals("{\"model\":\"m\"}", control.body("m", false));
    }

    @Test
    void keepAliveRequestsAreThrottledPerServerAndModel() {
        OllamaModelControl control = new OllamaModelControl(new ObjectMapper());
        long[] now = {0L};
        control.useNanoClock(() -> now[0]);
        String key = "http://rig:11434|" + PINNED;
        assertTrue(control.admitKeepResident(key));
        control.keepResidentInFlightForTest(key, false);
        assertFalse(control.admitKeepResident(key), "one per interval");
        now[0] += java.time.Duration.ofSeconds(9).toNanos();
        assertFalse(control.admitKeepResident(key));
        now[0] += java.time.Duration.ofSeconds(1).toNanos();
        assertTrue(control.admitKeepResident("http://rig:11434|" + OTHER), "another model is its own key");
        assertTrue(control.admitKeepResident(key), "due again after the interval");
        assertFalse(control.admitKeepResident(key), "and the request just admitted is still in flight");
    }

    @Test
    void theSameNamesAreTheSameModelAsInTheOperator() throws Exception {
        var doc = new ObjectMapper().readTree(java.nio.file.Files.readString(
                java.nio.file.Path.of("..", "testdata", "model-names.json")));
        assertTrue(doc.path("pairs").size() > 0);
        for (var pair : doc.path("pairs")) {
            String a = pair.path("a").asText();
            String b = pair.path("b").asText();
            ServerState fixedOnA = server("vllm", a);
            assertEquals(pair.path("same").asBoolean(), fixedOnA.offers(b), a + " vs " + b);
            assertEquals(pair.path("same").asBoolean(), ServerState.withTag(a).equals(ServerState.withTag(b)), a + " vs " + b);
        }
    }
}
