package kubemoot.ai.mcpgateway.authz;

import java.util.List;

/**
 * The default policy: the tool lists of the crew's agents, as the operator read them from the
 * Agent resources. An entry is a tool name ("search"), which names that tool on every server, or a
 * server and tool ("server/search"). An agent with no enabled list may use every tool, and a
 * disabled entry always wins. The call is allowed when any agent that runs as the caller's account
 * may make it.
 */
public class ToolListPolicy implements ToolCallPolicy {

    private static final char SEPARATOR = '/';

    @Override
    public Decision decide(Request request) {
        for (Caller.ToolLists agent : request.caller().agents()) {
            if (permits(agent, request.server(), request.tool())) {
                return Decision.allow();
            }
        }
        return Decision.deny("tool " + request.tool() + " of server " + request.server()
                + " is not enabled for crew " + crewLabel(request.caller()));
    }

    private static String crewLabel(Caller caller) {
        return caller.crew().isEmpty() ? caller.serviceAccount() : caller.crew();
    }

    private static boolean permits(Caller.ToolLists lists, String server, String tool) {
        boolean enabled = lists.enabledTools().isEmpty() || anyMatch(lists.enabledTools(), server, tool);
        return enabled && !anyMatch(lists.disabledTools(), server, tool);
    }

    private static boolean anyMatch(List<String> entries, String server, String tool) {
        return entries.stream().anyMatch(entry -> matches(entry, server, tool));
    }

    /** True when the entry names this tool, on any server or on this one. */
    static boolean matches(String entry, String server, String tool) {
        int slash = entry.indexOf(SEPARATOR);
        if (slash > 0 && slash < entry.length() - 1) {
            return entry.substring(0, slash).equals(server) && entry.substring(slash + 1).equals(tool);
        }
        return entry.equals(tool);
    }
}
