package kubemoot.ai.mcpgateway.model;

import com.fasterxml.jackson.annotation.JsonInclude;

import java.util.Map;

/**
 * A tool a backend MCP server offers. {@code annotations} are the server's MCP tool annotations
 * (readOnlyHint, idempotentHint, ...), passed on so a caller can decide whether an identical repeat
 * call may be answered from an earlier result; null when the server declares none. {@code perPerson}
 * is true in the shared list for a tool of a server that lists its tools per person, so a caller
 * that cannot learn one person's list knows which tools not to offer. {@code workspace} is true for a
 * tool of a server that reads or writes the crew's workspace: its calls name their discussion folder.
 */
public record ToolInfo(
    String name,
    String description,
    Map<String, Object> inputSchema,
    String serverId,
    String serverName,
    @JsonInclude(JsonInclude.Include.NON_NULL) Map<String, Object> annotations,
    @JsonInclude(JsonInclude.Include.NON_DEFAULT) boolean perPerson,
    @JsonInclude(JsonInclude.Include.NON_DEFAULT) boolean workspace
) {
    public ToolInfo(String name, String description, Map<String, Object> inputSchema, String serverId,
                    String serverName, Map<String, Object> annotations, boolean perPerson) {
        this(name, description, inputSchema, serverId, serverName, annotations, perPerson, false);
    }

    public ToolInfo(String name, String description, Map<String, Object> inputSchema,
                    String serverId, String serverName, Map<String, Object> annotations) {
        this(name, description, inputSchema, serverId, serverName, annotations, false);
    }

    public ToolInfo(String name, String description, Map<String, Object> inputSchema,
                    String serverId, String serverName) {
        this(name, description, inputSchema, serverId, serverName, null, false);
    }

    /** This tool marked as one of a server whose tools are listed per person, in the shared list. */
    public ToolInfo asPerPerson() {
        return new ToolInfo(name, description, inputSchema, serverId, serverName, annotations, true, workspace);
    }

    /** This tool marked as one of a server that reads or writes the crew's workspace. */
    public ToolInfo asWorkspace() {
        return new ToolInfo(name, description, inputSchema, serverId, serverName, annotations, perPerson, true);
    }
}
