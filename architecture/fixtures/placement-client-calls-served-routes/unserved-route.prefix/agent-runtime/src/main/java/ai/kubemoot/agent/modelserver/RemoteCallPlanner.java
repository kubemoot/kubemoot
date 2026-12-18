package ai.kubemoot.agent.modelserver;

public class RemoteCallPlanner {

    private static final String API = "/placement/v1";
    private static final String THREADS = API + "/threads/";

    public Optional<CallPlanner.Placement> place(CallPlanner.PlacementRequest request) {
        return answer(client.post(API + "/place", PlacementWire.requestJson(mapper, wire)));
    }

    private void waiting(String model, boolean active) {
        report("waits", () -> client.post(API + "/waits", body));
    }

    public void plan(String thread, JsonNode body) {
        client.post(THREADS + thread + "/plans", body);
    }
}
