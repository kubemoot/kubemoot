package kubemoot.ai.mcpgateway.config;

/**
 * The names the gateway uses on the MCP wire, in one place: the session header every MCP transport
 * shares, the name the gateway introduces itself by (as a client and as a server), and its version.
 */
public final class McpWire {

    /** The header that carries a Streamable HTTP session's id. */
    public static final String SESSION_HEADER = "Mcp-Session-Id";

    /** The name the gateway gives the MCP servers it calls and the clients that call it. */
    public static final String GATEWAY_NAME = "kubemoot-mcp-gateway";

    private static final String UNSTAMPED_VERSION = "0.0.0";

    private McpWire() {
    }

    /** The gateway's version as the build stamped it into the jar; 0.0.0 outside a built jar. */
    public static String version() {
        String version = McpWire.class.getPackage().getImplementationVersion();
        return version == null ? UNSTAMPED_VERSION : version;
    }
}
