package kubemoot.ai.mcpgateway.service;

import kubemoot.ai.mcpgateway.model.RequesterMeta;

import java.util.Optional;

/**
 * What one call of a server's tool has to pass, for the REST route and the MCP endpoint alike: the
 * tool is in the caller's list, and the discussion folder it names, if any, is one of the caller's
 * namespace and crew. A tool of a server that reads or writes the crew's workspace must name one.
 * The thread part of the folder is not bound: nothing the gateway reads records which discussion an
 * agent takes part in.
 */
public final class ToolCallRules {

    private static final String PREFIX_KEY = "workspacePrefix";
    private static final String REFUSED_TOOL = "refused: tool ";

    private ToolCallRules() {
    }

    /** Why a call of one of the gateway's own tools is not made, one sentence, or empty when it is. */
    public static Optional<String> metaRefusal(Caller caller, String tool) {
        return caller.mayUseMeta(tool) ? Optional.empty()
                : Optional.of(REFUSED_TOOL + tool + " is not in the tool list of " + caller.subject()
                        + "; a tool server names a gateway tool in spec.callsTools to use it");
    }

    /** Why the call is not made, one sentence, or empty when it is. */
    public static Optional<String> refusal(Caller caller, String server, String tool, boolean workspace, Object meta) {
        if (!caller.scope().allows(server, tool)) {
            return Optional.of(REFUSED_TOOL + tool + " of server " + server + " is not in the tool list of "
                    + caller.subject() + "; add it to the agent's enabledTools or the server's spec.callsTools");
        }
        return caller.operator() ? Optional.empty() : folderRefusal(caller, tool, workspace, meta);
    }

    private static Optional<String> folderRefusal(Caller caller, String tool, boolean workspace, Object meta) {
        Object prefix = RequesterMeta.sanitize(meta).get(PREFIX_KEY);
        if (prefix == null) {
            return workspace
                    ? Optional.of(REFUSED_TOOL + tool + " reads the crew's workspace, so the call names its "
                            + "discussion folder in _meta." + PREFIX_KEY + " as namespace/crew/thread/")
                    : Optional.empty();
        }
        return ownFolder(caller, prefix.toString()) ? Optional.empty()
                : Optional.of(REFUSED_TOOL + tool + " was called with a discussion folder of another "
                        + "namespace or crew than " + caller.subject() + "'s");
    }

    /** Whether the {@code namespace/crew/} part of a well-formed prefix is one of the caller's. */
    private static boolean ownFolder(Caller caller, String prefix) {
        int crewStart = prefix.indexOf('/') + 1;
        int threadStart = prefix.indexOf('/', crewStart) + 1;
        return caller.folders().contains(prefix.substring(0, threadStart));
    }
}
