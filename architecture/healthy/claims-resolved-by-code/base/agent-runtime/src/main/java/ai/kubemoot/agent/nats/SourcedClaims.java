package ai.kubemoot.agent.nats;

final class SourcedClaims {
    static final String UNSUPPORTED = "UNSUPPORTED";

    static String read(String agent, java.util.List<String> refs, Sources sources) {
        for (String ref : refs) {
            if (!sources.producedKey(agent, ref) && !sources.givenLabel(agent, ref)) {
                return UNSUPPORTED;
            }
        }
        return "SUPPORTED";
    }

    interface Sources {
        boolean producedKey(String agent, String ref);
        boolean givenLabel(String agent, String ref);
    }
}
