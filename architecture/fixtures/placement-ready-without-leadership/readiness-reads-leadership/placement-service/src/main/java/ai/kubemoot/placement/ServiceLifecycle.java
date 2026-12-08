package ai.kubemoot.placement;

/** The readiness check of the old design: Ready only on the leader. */
public class ServiceLifecycle {

    /** Ready only on the leader, so the Service has one endpoint. */
    @Readiness
    @Singleton
    public static class LeaderReadiness implements HealthCheck {
        private final Leadership leadership;

        @Override
        public HealthCheckResponse call() {
            boolean ready = leadership.isLeader();
            return HealthCheckResponse.named("placement-leader").status(ready).build();
        }
    }
}
