package kubemoot.ai.mcpgateway.service;

import java.util.List;

/**
 * Where a tool call goes, from the pair of server and tool name. A call is found on exactly one
 * server, found on none, or ambiguous (a bare name several servers offer). It is never resolved by
 * picking one of several servers.
 *
 * @param serverId  the registered server the call is forwarded to; null unless found
 * @param toolName  the name the server knows the tool by (any server prefix removed)
 * @param offeredBy the names of the servers that offer the tool, sorted; more than one when ambiguous
 */
public record ToolResolution(String serverId, String toolName, List<String> offeredBy) {

    static ToolResolution found(String serverId, String toolName, String serverName) {
        return new ToolResolution(serverId, toolName, List.of(serverName));
    }

    static ToolResolution notFound(String toolName) {
        return new ToolResolution(null, toolName, List.of());
    }

    static ToolResolution ambiguous(String toolName, List<String> servers) {
        return new ToolResolution(null, toolName, List.copyOf(servers));
    }

    public boolean isFound() {
        return serverId != null;
    }

    public boolean isAmbiguous() {
        return serverId == null && offeredBy.size() > 1;
    }

    /** Why the call is not routed, in words that tell the caller what to change; null when found. */
    public String failure() {
        if (isFound()) {
            return null;
        }
        if (isAmbiguous()) {
            return "Tool " + toolName + " is offered by several servers (" + String.join(", ", offeredBy)
                + "); name the server the call is for";
        }
        return "Tool not found: " + toolName;
    }
}
