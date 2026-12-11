package ai.kubemoot.agent.nats;

final class ReviewConvening {

    enum When { ALWAYS, DISAGREEMENT, NEVER }

    static When when(Optional<String> value) {
        return parse(When.class, value, When.ALWAYS, "when");
    }

    private static <E extends Enum<E>> E parse(Class<E> type, Optional<String> value, E fallback, String setting) {
        var text = value.orElse("").strip();
        if (text.isEmpty()) return fallback;
        for (E e : type.getEnumConstants()) {
            if (e.name().replace("_", "").equalsIgnoreCase(text)) return e;
        }
        log.warn("Unknown review {} '{}'; using {}", setting, text, fallback);
        return type.getEnumConstants()[type.getEnumConstants().length - 1];
    }
}
