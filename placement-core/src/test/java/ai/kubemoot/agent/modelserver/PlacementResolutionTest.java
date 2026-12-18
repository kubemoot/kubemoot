package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.modelserver.PlacementWire.ModelNeed;
import ai.kubemoot.agent.modelserver.PlacementWire.PlaceRequest;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * What the service fills in when a caller leaves a footprint or a KV need out, and that the one resolution
 * is the one the agent runtime uses (it calls {@link EngineFits} and {@link KvCacheEstimator} too).
 */
class PlacementResolutionTest {

    private static final ObjectMapper M = new ObjectMapper();
    private static final AgentIdentity ID = new AgentIdentity("crew-ns", "triager", "pilot");
    private static final String MODEL = "qwen3:14b";
    private static final String SMALL = "qwen3:8b";
    private static final String THREAD = "t";
    private static final String PHASE = "mulling";
    private static final int PROMPT_CHARS = 2_000;

    private static ServerState server(String name, Map<String, Long> footprints) {
        return new ServerState(name, "http://" + name + ":11434", 2, 0, 0, List.copyOf(footprints.keySet()), true,
                "2026-10-20T00:00:00Z", 32_000, footprints, Map.of(), 8_192, Map.of());
    }

    private static PlaceRequest sidecarShaped(String... models) {
        List<ModelNeed> needs = java.util.Arrays.stream(models).map(m -> new ModelNeed(m, 0, 0)).toList();
        return new PlaceRequest(ID, THREAD, PHASE, "", needs, 500, true, 256, PROMPT_CHARS);
    }

    @Test
    void aMissingFootprintIsTheLargestAServerReports() {
        var states = List.of(server("a", Map.of(MODEL, 8_000L)), server("b", Map.of(MODEL, 9_500L)));
        assertEquals(9_500L, sidecarShaped(MODEL).toPlacementRequest(states).footprint().applyAsLong(MODEL));
    }

    @Test
    void thePreferredModelFallsBackToTheNameEstimateAndAnAlternativeDoesNot() {
        var states = List.of(server("a", Map.of()));
        var r = sidecarShaped("llama-70b", "gemma-9b").toPlacementRequest(states);
        assertEquals(KvCacheEstimator.estimateColdOccupancyMiB("llama-70b"), r.footprint().applyAsLong("llama-70b"));
        assertTrue(r.footprint().applyAsLong("llama-70b") > 0);
        assertEquals(0L, r.footprint().applyAsLong("gemma-9b"));
    }

    @Test
    void aModelNoServerReportsAndNoNameSizesStaysZero() {
        var r = sidecarShaped("mystery").toPlacementRequest(List.of(server("a", Map.of())));
        assertEquals(0L, r.footprint().applyAsLong("mystery"));
    }

    @Test
    void theRequestsResolutionIsTheSharedResolution() {
        var states = List.of(server("a", Map.of(MODEL, 9_000L)));
        var r = sidecarShaped(MODEL, SMALL).toPlacementRequest(states);
        for (String m : List.of(MODEL, SMALL)) {
            assertEquals(EngineFits.resolvedFootprintMiB(states, m, MODEL), r.footprint().applyAsLong(m));
            assertEquals(KvCacheEstimator.kvNeedMiB(m, PROMPT_CHARS, 256), r.kv().applyAsLong(m));
        }
        assertTrue(r.kv().applyAsLong(MODEL) > 0);
    }

    @Test
    void theKvNeedCountsThePromptTokensWhenNoCharactersAreNamed() {
        var noChars = new PlaceRequest(ID, THREAD, "", "", List.of(new ModelNeed(MODEL, 0, 0)), 500, true, 256, 0);
        var r = noChars.toPlacementRequest(List.of(server("a", Map.of(MODEL, 9_000L))));
        assertEquals(KvCacheEstimator.estimateMiB(MODEL, 500, 256), r.kv().applyAsLong(MODEL));
    }

    @Test
    void aStatedFootprintAndKvNeedAreKept() {
        var stated = new PlaceRequest(ID, THREAD, "", "", List.of(new ModelNeed(MODEL, 7_000, 123, 40)), 0, true);
        var r = stated.toPlacementRequest(List.of());
        assertEquals(7_000L, r.footprint().applyAsLong(MODEL));
        assertEquals(123L, r.kv().applyAsLong(MODEL));
        assertEquals(40L, r.outputTokens().applyAsLong(MODEL));
    }

    @Test
    void theSevenArgumentConstructorNamesNoCapAndNoCharacters() {
        var r = new PlaceRequest(ID, THREAD, "", "", List.of(new ModelNeed(MODEL, 1, 1)), 10, false);
        assertEquals(0L, r.maxOutputTokens());
        assertEquals(0, r.promptChars());
    }

    @Test
    void aNegativeCapOrCharacterCountIsClampedAtZero() {
        var r = new PlaceRequest(ID, THREAD, "", "", List.of(new ModelNeed(MODEL, 1, 1)), 10, false, -5, -9);
        assertEquals(0L, r.maxOutputTokens());
        assertEquals(0, r.promptChars());
    }

    @Test
    void aSidecarShapedRequestAndTheExpectedOutputSurviveTheWire() {
        var wire = new PlaceRequest(ID, THREAD, PHASE, "", List.of(new ModelNeed(MODEL, 0, 0, 60)), 500, true, 256, PROMPT_CHARS);
        assertEquals(wire, PlacementWire.requestFrom(M.valueToTree(PlacementWire.requestJson(M, wire))));
    }

    @Test
    void aPlacementRequestKeepsItsExpectedOutputThroughTheWireRoundTrip() {
        var original = new CallPlanner.PlacementRequest(MODEL, List.of(), List.of(server("a", Map.of(MODEL, 9_000L))),
                m -> 9_000L, m -> 512L, 1_200L, true, m -> 77L);
        var back = PlaceRequest.of(ID, THREAD, PHASE, "", original).toPlacementRequest(original.states());
        assertEquals(77L, back.outputTokens().applyAsLong(MODEL));
        assertEquals(9_000L, back.footprint().applyAsLong(MODEL));
    }
}
