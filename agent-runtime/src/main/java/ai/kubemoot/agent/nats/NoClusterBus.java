package ai.kubemoot.agent.nats;

import io.nats.client.Connection;
import jakarta.enterprise.context.ApplicationScoped;

/**
 * The {@link NatsLink} every placement object in the agent is built over: a bus with no connection.
 *
 * <p>The cluster buckets (server state, tickets, demand, scheduler performance, model quality) live in the
 * KUBEMOOT account, and an agent's user holds no grant on them. The agent places its calls through the
 * placement service over HTTP and reads the picture of the servers from it; where the service is not
 * configured, placement reports no state and the call runs on the model server the agent was bound to.
 * An agent reaches NATS only through its own {@link NatsConnectionProvider}, for its crew's assets.</p>
 */
@ApplicationScoped
public class NoClusterBus implements NatsLink {

    @Override
    public boolean isAvailable() {
        return false;
    }

    @Override
    public Connection getConnection() {
        return null;
    }
}
