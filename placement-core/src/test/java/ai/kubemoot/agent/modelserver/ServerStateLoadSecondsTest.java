package ai.kubemoot.agent.modelserver;

import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** How long a model takes to become ready on a server: the observed switch, else the calibrated load. */
class ServerStateLoadSecondsTest {

    private static final String MODEL = "qwen3:32b";

    private static ServerState server(Map<String, ModelSpeed> speeds, Map<String, Long> switchCostMs) {
        return new ServerState("rig0", "http://rig0", 1, 0, 0, List.of(), true, "2026-01-01T00:00:00Z",
                32_000, Map.of(), Map.of(), 0L, Map.of(), speeds, "vllm", Map.of(), null, null, null, switchCostMs);
    }

    @Test
    void theObservedSwitchWinsOverTheCalibratedLoad() {
        var s = server(Map.of(MODEL, new ModelSpeed(50_000, 1, 1, 0, 0)), Map.of(MODEL, 12_000L));
        assertEquals(Optional.of(12.0), s.loadSeconds(MODEL));
    }

    @Test
    void withoutAnObservedSwitchTheCalibratedLoadIsUsed() {
        var s = server(Map.of(MODEL, new ModelSpeed(50_000, 1, 1, 0, 0)), Map.of());
        assertEquals(Optional.of(50.0), s.loadSeconds(MODEL));
    }

    @Test
    void aCalibratedLoadOfZeroOrLessIsNoMeasurement() {
        assertTrue(server(Map.of(MODEL, new ModelSpeed(0, 1, 1, 0, 0)), Map.of()).loadSeconds(MODEL).isEmpty());
        assertTrue(server(Map.of(MODEL, new ModelSpeed(-5, 1, 1, 0, 0)), Map.of()).loadSeconds(MODEL).isEmpty());
        assertEquals(Optional.of(50.0), server(Map.of(MODEL, new ModelSpeed(50_000, 1, 1, 0, 0)), Map.of(MODEL, 0L))
                .loadSeconds(MODEL), "an observed switch of zero falls through to the calibrated load");
    }

    @Test
    void withNeitherTheLoadIsUnknown() {
        assertTrue(server(Map.of(), Map.of()).loadSeconds(MODEL).isEmpty());
        assertTrue(server(Map.of(), Map.of()).loadSeconds(null).isEmpty());
        assertTrue(server(null, null).loadSeconds(MODEL).isEmpty());
    }
}
