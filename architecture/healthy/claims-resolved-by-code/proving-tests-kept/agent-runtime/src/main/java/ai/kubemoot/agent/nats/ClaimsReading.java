package ai.kubemoot.agent.nats;

final class ClaimsReading {
    private static String claimsNote() {
        return "note";
    }
    private final boolean on;

    ClaimsReading(boolean on) {
        this.on = on;
    }

    String promptNote() {
        return on ? claimsNote() : "";
    }

    Object of(String threadId) {
        if (!on) {
            return null;
        }
        return SourcedClaims.read("a", java.util.List.of(), null);
    }
}
