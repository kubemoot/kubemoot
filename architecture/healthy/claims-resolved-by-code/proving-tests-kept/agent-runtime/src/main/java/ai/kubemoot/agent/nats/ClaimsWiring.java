package ai.kubemoot.agent.nats;

final class ClaimsWiring {
    ClaimsReading reading() {
        return ClaimsReading.fromConfig(null, null, null);
    }
}
