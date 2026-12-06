package ai.kubemoot.agent.modelserver;

import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** A call's model comes from what the servers offer: a configured name is a preference, never the default. */
class AvailableModelsTest {

    private static ServerState server(String name, boolean ready, List<String> loaded, Map<String, Long> onDisk) {
        return new ServerState(name, "http://" + name, 1, 0, 0, loaded, ready, "2026-12-06T00:00:00Z", 16_000,
                Map.of(), onDisk, 0L, Map.of());
    }

    private static final ServerState LAPTOP = server("ollama-laptop", true, List.of("qwen3:8b"), Map.of());

    @Test
    void aConfiguredModelThatAReadyServerHasIsKept() {
        assertEquals("qwen3:8b", AvailableModels.bound("qwen3:8b", List.of(LAPTOP)));
    }

    @Test
    void aConfiguredModelNoServerHasGivesWayToTheBestAvailable() {
        assertEquals("qwen3:8b", AvailableModels.bound("qwen3:32b", List.of(LAPTOP)));
    }

    @Test
    void noConfiguredModelTakesTheBestAvailable() {
        assertEquals("qwen3:8b", AvailableModels.bound(AvailableModels.UNSET, List.of(LAPTOP)));
        assertEquals("qwen3:8b", AvailableModels.bound("", List.of(LAPTOP)));
        assertEquals("qwen3:8b", AvailableModels.bound(null, List.of(LAPTOP)));
    }

    @Test
    void theBestAvailableIsTheLargestAcrossServersLoadedOrOnDisk() {
        var vllm = server("vllm-cpu", true, List.of(), Map.of("qwen3:14b", 9_000L));
        assertEquals(List.of("qwen3:14b", "qwen3:8b"), AvailableModels.offered(List.of(LAPTOP, vllm)));
        assertEquals("qwen3:14b", AvailableModels.bound("unset", List.of(LAPTOP, vllm)));
    }

    @Test
    void aServerThatIsNotReadyOffersNothing() {
        var asleep = server("rig", false, List.of("qwen3:32b"), Map.of());
        assertTrue(AvailableModels.offered(List.of(asleep)).isEmpty());
        assertEquals("qwen3:8b", AvailableModels.bound("qwen3:32b", List.of(asleep, LAPTOP)));
    }

    @Test
    void withNoStateOrNoModelTheConfiguredNameIsKeptSoTheRefusalNamesIt() {
        assertEquals("unset", AvailableModels.bound("unset", List.of()));
        assertEquals("unset", AvailableModels.bound("unset", null));
        assertEquals("qwen3:32b", AvailableModels.bound("qwen3:32b", List.of(server("rig", false, List.of(), Map.of()))));
    }

    @Test
    void aFixedServerOffersOnlyItsFixedModel() {
        var fixed = new ServerState("fixed", "http://fixed", 1, 0, 0, List.of("qwen3:8b", "llama3:70b"), true,
                "2026-12-06T00:00:00Z", 16_000, Map.of(), Map.of(), 0L, Map.of(), Map.of(), "vllm", Map.of(), null, null,
                null, Map.of(), Map.of(), Map.of(), "qwen3:8b");
        assertEquals(List.of("qwen3:8b"), AvailableModels.offered(List.of(fixed)));
    }

    @Test
    void onlyARealNameIsDeclared() {
        assertTrue(AvailableModels.isDeclared("qwen3:8b"));
        assertFalse(AvailableModels.isDeclared("unset"));
        assertFalse(AvailableModels.isDeclared(" "));
        assertFalse(AvailableModels.isDeclared(null));
    }

    @Test
    void theNamedCauseIsFoundThroughWrapping() {
        var cause = new NoModelAvailableException("none");
        assertTrue(NoModelAvailableException.causes(new RuntimeException("wrapped", cause)));
        assertFalse(NoModelAvailableException.causes(new RuntimeException("other")));
        assertFalse(NoModelAvailableException.causes(null));
    }
}
