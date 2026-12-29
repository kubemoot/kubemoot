package kubemoot.ai.mcpgateway.service;

import kubemoot.ai.mcpgateway.model.ToolInfo;

import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Set;

/**
 * The names a client of the gateway's MCP endpoint sees. A tool keeps its own name, except where two
 * servers offer one name: then each is {@code server__tool}, and only those. The call is routed by
 * the server and the tool, and the prefix is removed before it reaches the server.
 */
final class ToolNames {

    /** Joins the server and the tool in the name a client sees when two servers offer one tool name. */
    static final String SEPARATOR = "__";

    private ToolNames() {
    }

    /** The tools with the names a client sees: unique, prefixed only where two servers share a name. */
    static List<ToolInfo> exposed(List<ToolInfo> tools) {
        Map<String, Set<String>> serversByName = new HashMap<>();
        for (ToolInfo tool : tools) {
            serversByName.computeIfAbsent(tool.name(), n -> new HashSet<>()).add(tool.serverName());
        }
        return tools.stream()
            .map(tool -> serversByName.get(tool.name()).size() > 1 ? renamed(tool) : tool)
            .toList();
    }

    private static ToolInfo renamed(ToolInfo tool) {
        return new ToolInfo(qualified(tool.serverName(), tool.name()), tool.description(), tool.inputSchema(),
            tool.serverId(), tool.serverName(), tool.annotations(), tool.perPerson(), tool.workspace());
    }

    static String qualified(String server, String tool) {
        return server + SEPARATOR + tool;
    }

    /** The server and tool a {@code server__tool} name stands for; server names hold no underscore, so the first one splits. */
    static Optional<String[]> split(String name) {
        if (name == null) {
            return Optional.empty();
        }
        int at = name.indexOf(SEPARATOR);
        if (at <= 0 || at + SEPARATOR.length() >= name.length()) {
            return Optional.empty();
        }
        return Optional.of(new String[] {name.substring(0, at), name.substring(at + SEPARATOR.length())});
    }
}
