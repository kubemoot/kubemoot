package ai.kubemoot.agent.nats;

final class ReviewConvening {

    enum When { ALWAYS, DISAGREEMENT, NEVER }

    static When when(Optional<String> value) {
        var text = value.orElse("").strip();
        if (text.isEmpty()) return When.ALWAYS;
        for (When w : When.values()) {
            if (w.name().equalsIgnoreCase(text)) return w;
        }
        return When.DISAGREEMENT;
    }
}
