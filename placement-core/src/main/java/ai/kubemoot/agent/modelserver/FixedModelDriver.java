package ai.kubemoot.agent.modelserver;

import java.util.List;

/**
 * The driver for a server that serves one fixed model ({@link ServerState#isFixed()}, the
 * operator's {@code swappable: false}). Its owner decided which model is resident there, and the
 * operator keeps it so (it wakes or loads it once and never sleeps or unloads it, and holds the
 * server not ready meanwhile), so the runtime asks for nothing: {@link #warm}, {@link #release}
 * and {@link #ensureReady} do nothing, and {@link #canRelease()} is false, so no eviction is ever
 * planned on it. Capacity and wait questions still come from the engine's own driver, since
 * the work on the server is scheduled as before.
 */
final class FixedModelDriver implements EngineDriver {

    private final EngineDriver engineDriver;

    FixedModelDriver(EngineDriver engineDriver) {
        this.engineDriver = engineDriver;
    }

    @Override
    public SwitchCostProfile costProfile() {
        return engineDriver.costProfile();
    }

    @Override
    public boolean hasFreeCapacity(ServerState server, int inFlightCalls) {
        return engineDriver.hasFreeCapacity(server, inFlightCalls);
    }

    @Override
    public double expectedWaitSeconds(ServerState server, List<Double> inFlightElapsedSeconds, double callSeconds) {
        return engineDriver.expectedWaitSeconds(server, inFlightElapsedSeconds, callSeconds);
    }

    @Override
    public void warm(String endpoint, String model) {
        // the fixed model stays resident: nothing to start
    }

    @Override
    public boolean release(String endpoint, String model) {
        return false; // never freed
    }

    @Override
    public void warm(ServerState server, String model) {
        // the fixed model stays resident: nothing to start
    }

    @Override
    public void warm(ServerState server, String model, String ticketId) {
        // the fixed model stays resident: nothing to start
    }

    @Override
    public boolean release(ServerState server, String model) {
        return false; // never freed
    }

    @Override
    public boolean ensureReady(ServerState server, String model) {
        return false; // nothing to wake: the call goes straight to the server
    }

    @Override
    public boolean ensureReady(ServerState server, String model, String ticketId) {
        return false;
    }

    @Override
    public boolean canRelease() {
        return false;
    }

    @Override
    public void keepResident(ServerState server, String model) {
        engineDriver.keepResident(server, model);
    }
}
