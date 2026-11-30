package ai.kubemoot.agent.mcp;

import java.util.Optional;

/**
 * A tool as the gateway keys it: the MCPServer that offers it and its name there. Two servers may
 * offer the same name; the pair is what a call is routed by, never the name alone.
 *
 * <p>An agent declares a tool bare ({@code search}) or with its server ({@code server/search}). When
 * two servers an agent can use offer one name, the model is given {@code server__search} instead; the
 * prefix is removed before the call, which the gateway routes by the server.
 */
record ToolRef(String server, String name) {

    /** Joins the server and the tool in an Agent's {@code enabledTools} entry. */
    static final String DECLARED_SEPARATOR = "/";
    /** Joins the server and the tool in the name the model sees when two servers offer one name. */
    static final String MODEL_SEPARATOR = "__";

    ToolRef {
        server = server == null ? "" : server;
    }

    /** True when the gateway said which server offers the tool. */
    boolean hasServer() {
        return !server.isEmpty();
    }

    /** The Agent {@code enabledTools} form that names this tool and its server. */
    String qualified() {
        return server + DECLARED_SEPARATOR + name;
    }

    /** The name the model sees when another server offers the same tool name. */
    String prefixed() {
        return server + MODEL_SEPARATOR + name;
    }

    /** The {@code server/tool} declaration as a ref; empty for a bare name. */
    static Optional<ToolRef> parseDeclared(String entry) {
        if (entry == null) {
            return Optional.empty();
        }
        int slash = entry.indexOf(DECLARED_SEPARATOR);
        if (slash <= 0 || slash == entry.length() - 1) {
            return Optional.empty();
        }
        return Optional.of(new ToolRef(entry.substring(0, slash), entry.substring(slash + 1)));
    }
}
