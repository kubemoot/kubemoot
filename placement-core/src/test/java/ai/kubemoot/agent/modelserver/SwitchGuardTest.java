package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.modelserver.LearnedPlacement.Prediction;
import ai.kubemoot.agent.modelserver.PlacementSurvey.Surveyed;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.*;

/** The thrash guard: a model switch is chosen only when its saving over the expected calls exceeds its cost. */
class SwitchGuardTest {

    private static final String RESIDENT = "qwen3.8:27b";
    private static final String OTHER = "qwen3:32b";

    private static ServerState server(String name, List<String> loaded) {
        return new ServerState(name, "http://" + name, 1, 0, 0, loaded, true, "2026-01-01T00:00:00Z",
                32_000, Map.of(), Map.of(), 0L, Map.of(),
                Map.of(RESIDENT, new ModelSpeed(60_000, 1, 1, 0, 0), OTHER, new ModelSpeed(60_000, 1, 1, 0, 0)));
    }

    private static Surveyed option(String model, ServerState server, boolean warm, double wait, double load,
                                   double generate) {
        return new Surveyed(model, new ServerSelector.Option(server, warm, wait == 0.0, wait),
                Optional.of(new Prediction(wait, load, 0.0, generate)));
    }

    private final ServerState rig = server("rig0", List.of(RESIDENT));
    private final Map<String, ModelDemand> noDemand = Map.of();

    @Test
    void nothingResidentAmongTheContendersMeansTheSoonestWinsWithoutAGuard() {
        var cold = option(OTHER, server("rig1", List.of()), false, 0, 60, 5);
        var choice = SwitchGuard.choose(List.of(cold), noDemand).orElseThrow();
        assertSame(cold, choice.pick());
        assertEquals("", choice.note());
    }

    @Test
    void aResidentSoonestIsPlacedWithoutAGuardNote() {
        var warm = option(RESIDENT, rig, true, 0, 0, 5);
        var cold = option(OTHER, server("rig1", List.of()), false, 0, 60, 5);
        assertSame(warm, SwitchGuard.choose(List.of(cold, warm), noDemand).orElseThrow().pick());
    }

    @Test
    void aSwitchThatFinishesThisCallSoonerButCostsTheNextCallsMoreIsRefused() {
        // The resident copy is queued 10s behind another call; the other model is idle on a second server
        // and would finish this call 3s sooner, but taking it gives up the 27b there, which two calls expect.
        ServerState busy = server("rig0", List.of(RESIDENT));
        ServerState other = server("rig1", List.of(RESIDENT));
        var resident = option(RESIDENT, busy, true, 10, 0, 5);          // total 15
        var switched = option(OTHER, other, false, 0, 12, 0.5);         // total 12.5
        var demand = Map.of(RESIDENT, new ModelDemand(0, 1, 2.0, 0.0, 0L), OTHER, new ModelDemand(0, 0, 0.1, 0.0, 0L));

        var choice = SwitchGuard.choose(List.of(resident, switched), demand).orElseThrow();

        assertSame(resident, choice.pick());
        assertTrue(choice.note().startsWith("kept " + RESIDENT + " resident"), choice.note());
    }

    @Test
    void aSwitchWhoseSavingOverTheExpectedCallsExceedsItsCostIsMade() {
        ServerState idleRig = server("rig1", List.of());
        var resident = option(RESIDENT, rig, true, 40, 0, 5);           // total 45
        var switched = option(OTHER, idleRig, false, 0, 10, 2);         // total 12; saving 43 per call
        var demand = Map.of(OTHER, new ModelDemand(0, 2, 3.0, 0.0, 0L));

        var choice = SwitchGuard.choose(List.of(resident, switched), demand).orElseThrow();

        assertSame(switched, choice.pick());
        assertTrue(choice.note().startsWith("switch to " + OTHER + " pays"), choice.note());
    }

    @Test
    void withNoRecentDemandTheOneCallDecides() {
        var resident = option(RESIDENT, rig, true, 20, 0, 5);           // total 25
        var switched = option(OTHER, server("rig1", List.of()), false, 0, 10, 5);   // total 15
        assertSame(switched, SwitchGuard.choose(List.of(resident, switched), noDemand).orElseThrow().pick());
        assertSame(switched, SwitchGuard.choose(List.of(resident, switched), null).orElseThrow().pick());
    }

    @Test
    void noContendersChooseNothing() {
        assertTrue(SwitchGuard.choose(List.of(), noDemand).isEmpty());
    }
}
