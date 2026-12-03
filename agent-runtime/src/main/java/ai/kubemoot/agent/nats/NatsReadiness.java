package ai.kubemoot.agent.nats;

import jakarta.enterprise.context.ApplicationScoped;
import jakarta.inject.Inject;
import org.eclipse.microprofile.health.HealthCheck;
import org.eclipse.microprofile.health.HealthCheckResponse;
import org.eclipse.microprofile.health.Readiness;

/**
 * The agent is not ready while its NATS connection is down: the client reconnects by itself and
 * re-reads its credential, and the pod is ready again the moment it is connected. A pod that never
 * had a connection to lose, or runs without NATS, is not held back.
 */
@Readiness
@ApplicationScoped
public class NatsReadiness implements HealthCheck {

    private final NatsConnectionProvider connections;

    @Inject
    public NatsReadiness(NatsConnectionProvider connections) {
        this.connections = connections;
    }

    @Override
    public HealthCheckResponse call() {
        return HealthCheckResponse.named("nats-connection").status(!connections.isDisconnected()).build();
    }
}
