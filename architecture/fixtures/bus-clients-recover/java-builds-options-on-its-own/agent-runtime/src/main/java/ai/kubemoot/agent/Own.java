package ai.kubemoot.agent;

class Own {
    Object build() {
        return new Options.Builder().server("nats://nats:4222").maxReconnects(-1).build();
    }
}
