package ai.kubemoot.agent.nats;

public record NatsConnectionSettings(String url) {
    public Options.Builder configure(Options.Builder builder) {
        builder.maxReconnects(-1).reconnectWait(RECONNECT_WAIT);
        builder.authHandler(Nats.credentials(credsFile));
        return builder;
    }
}
