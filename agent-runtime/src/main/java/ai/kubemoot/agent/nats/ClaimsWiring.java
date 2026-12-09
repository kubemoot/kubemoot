package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;

import java.util.function.Supplier;

/**
 * How a process that reads a discussion holds its {@link ClaimsReading}: the coordinator for the
 * synthesis and an agent for a review use this one piece, so both read claims through the same
 * path. The reading is built the first time it is needed from the operator's switch, and a test can
 * put another in its place.
 */
final class ClaimsWiring {

    private final Supplier<ClaimsReading> factory;
    private volatile ClaimsReading reading;

    ClaimsWiring(Supplier<ClaimsReading> factory) {
        this.factory = factory;
    }

    /** The wiring of the agent this process runs: its reading comes from the operator's switch, on first use. */
    static ClaimsWiring configured(NatsConnectionProvider natsProvider, ai.kubemoot.agent.chat.ChatService chatService,
                                   DiscussionMetrics metrics) {
        return new ClaimsWiring(() -> ClaimsReading.fromConfig(natsProvider, chatService, metrics));
    }

    /** The reading, built on first use. */
    ClaimsReading reading() {
        ClaimsReading current = reading;
        if (current == null) {
            current = factory.get();
            reading = current;
        }
        return current;
    }

    /** For tests: the reading this process uses. */
    void use(ClaimsReading other) {
        this.reading = other;
    }

    /** What a message keeps of its evidence for the reader: the evidence when claims are on, nothing when off. */
    JsonNode evidenceOf(JsonNode message, String metadataField) {
        return reading().on() ? message.path(metadataField).path("evidence") : null;
    }
}
