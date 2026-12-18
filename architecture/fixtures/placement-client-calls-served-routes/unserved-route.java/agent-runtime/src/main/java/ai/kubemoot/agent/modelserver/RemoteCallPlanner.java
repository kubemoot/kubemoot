package ai.kubemoot.agent.modelserver;

public class RemoteCallPlanner {

    private static final String API = "/placement/v1";

    public Optional<CallPlanner.Placement> place(CallPlanner.PlacementRequest request) {
        return answer(client.post(API + "/schedule", PlacementWire.requestJson(mapper, wire)));
    }

    private void waiting(String model, boolean active) {
        report("waits", () -> client.post(API + "/waits", body));
    }
}
