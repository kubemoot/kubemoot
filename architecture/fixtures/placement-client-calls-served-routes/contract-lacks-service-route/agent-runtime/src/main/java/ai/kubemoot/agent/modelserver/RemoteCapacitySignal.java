package ai.kubemoot.agent.modelserver;

public class RemoteCapacitySignal implements CapacitySignal {

    private static final String API = "/placement/v1/capacity";

    public boolean ensureWatching() {
        return client.get(API).status() == 200;
    }

    private boolean holdOpen(Duration slice) {
        return client.post(API + "/await", body).status() == 200;
    }
}
