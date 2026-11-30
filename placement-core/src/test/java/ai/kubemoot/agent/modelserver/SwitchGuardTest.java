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

    @Test
    void aTieOfSavingAndCostKeepsTheResidentModel() {
        // Saving per call 22 over 1 call; cost: load 10 plus a 12s return weighted 1 = 22.
        ServerState holder = new ServerState("rig3", "http://rig3", 1, 0, 0, List.of(RESIDENT), true, "2026-01-01T00:00:00Z",
                32_000, Map.of(), Map.of(), 0L, Map.of(), Map.of(RESIDENT, new ModelSpeed(12_000, 1, 1, 0, 0)));
        var resident = option(RESIDENT, rig, true, 22, 0, 0);            // total 22
        var switched = option(OTHER, holder, false, 0, 10, 0);           // total 10; per call 22 - 0 = 22
        var demand = Map.of(RESIDENT, new ModelDemand(1, 0, 0.0, 0.0, 0L));
        var choice = SwitchGuard.choose(List.of(resident, switched), demand).orElseThrow();
        assertSame(resident, choice.pick(), choice.note());
        assertTrue(choice.note().startsWith("kept"), choice.note());
    }

    @Test
    void aSwitchWhoseSavingIsBelowItsLoadIsRefused() {
        // Soonest by total (10 against 12), but per call it saves 12 - (10 - 9) = 11 against a 9s load plus a
        // weighted return of 3 x 1: 12 > 11, so the resident stays.
        ServerState holder = new ServerState("rig3", "http://rig3", 1, 0, 0, List.of(RESIDENT), true, "2026-01-01T00:00:00Z",
                32_000, Map.of(), Map.of(), 0L, Map.of(), Map.of(RESIDENT, new ModelSpeed(3_000, 1, 1, 0, 0)));
        var resident = option(RESIDENT, rig, true, 12, 0, 0);
        var switched = option(OTHER, holder, false, 0, 9, 1);
        var demand = Map.of(RESIDENT, new ModelDemand(1, 0, 0.0, 0.0, 0L));
        assertSame(resident, SwitchGuard.choose(List.of(resident, switched), demand).orElseThrow().pick());
    }

    @Test
    void aServerThatPublishesNoLoadedModelsHasNoReturnCost() {
        ServerState bare = new ServerState("rig1", "http://rig1", 1, 0, 0, null, true, "2026-01-01T00:00:00Z",
                32_000, Map.of(), Map.of(), 0L, Map.of(), Map.of());
        var resident = option(RESIDENT, rig, true, 20, 0, 0);
        var switched = option(OTHER, bare, false, 0, 10, 0);
        assertSame(switched, SwitchGuard.choose(List.of(resident, switched), noDemand).orElseThrow().pick());
    }

    @Test
    void aRarelyUsedModelIsLoadedOnceEnoughCallsWaitForIt() {
        // The server holds the busy 27b; the 32b is wanted rarely. One call does not pay for the switch,
        // but each call waiting for it adds its saving until the switch pays.
        ServerState holder = server("rig0", List.of(RESIDENT));
        var resident = option(RESIDENT, holder, true, 30, 0, 0);          // total 30
        var switched = option(OTHER, holder, false, 0, 20, 0);            // total 20, per call 30 - 0 = 30
        boolean switchedEventually = false;
        for (int waiters = 0; waiters <= 20 && !switchedEventually; waiters++) {
            var demand = Map.of(RESIDENT, new ModelDemand(0, 0, 4.0, 0.0, 0L),
                    OTHER, new ModelDemand(waiters, 0, 0.0, 0.0, 0L));
            switchedEventually = SwitchGuard.choose(List.of(resident, switched), demand).orElseThrow().pick() == switched;
            if (waiters == 0) {
                assertFalse(switchedEventually, "a lone call does not pay for a switch that gives up a busy model");
            }
        }
        assertTrue(switchedEventually, "a rarely used model must not starve while calls wait for it");
    }

    @Test
    void aSwitchThatCannotStartNowIsNotChosenAndTheResidentIsKept() {
        var resident = option(RESIDENT, rig, true, 5, 0, 5);              // total 10, can start? wait 5 -> no free slot
        var coldBusy = new Surveyed(OTHER, new ServerSelector.Option(server("rig1", List.of()), false, false, 0.0),
                Optional.of(new Prediction(0, 1, 0, 1)));                 // total 2 but no free slot
        var choice = SwitchGuard.choose(List.of(resident, coldBusy), noDemand).orElseThrow();
        assertSame(resident, choice.pick());
    }
}
