package kubemoot.ai.mcpgateway.model;

import java.util.LinkedHashMap;
import java.util.Map;

/**
 * One tool call as the gateway forwards it to an MCP server: the tool's name at that server, its
 * arguments, and the part of the caller's {@code _meta} that may travel on (see
 * {@link RequesterMeta}: the requester's time zone and date and the thread's workspace prefix,
 * each re-validated). The conversation and principal ids are not forwarded here; the caller
 * reads them from the raw {@code _meta} and passes them on as a {@link CallerIdentity}.
 *
 * @param meta the forwardable subset, never null, empty when the caller sent nothing usable
 */
public record ToolCall(String name, Map<String, Object> arguments, Map<String, Object> meta) {

    public ToolCall {
        arguments = arguments == null ? Map.of() : arguments;
        meta = meta == null ? Map.of() : meta;
    }

    /** A call whose {@code _meta} is reduced to what a tool server may be sent. */
    public static ToolCall of(String name, Map<String, Object> arguments, Object rawMeta) {
        return new ToolCall(name, arguments, RequesterMeta.sanitize(rawMeta));
    }

    /** This call with the person's two ids in its {@code _meta}; ids only, never a token. */
    public ToolCall withContext(CallerIdentity who) {
        var withIds = new LinkedHashMap<String, Object>(meta);
        withIds.put(CallerIdentity.CONVERSATION_KEY, who.conversationId());
        withIds.put(CallerIdentity.PRINCIPAL_KEY, who.principalId());
        return new ToolCall(name, arguments, withIds);
    }

    /** The same call under another tool name, as the server it is routed to knows the tool. */
    public ToolCall named(String serverToolName) {
        return new ToolCall(serverToolName, arguments, meta);
    }

    /** The {@code _meta} to send, or null when there is none to send. */
    public Map<String, Object> metaOrNull() {
        return meta.isEmpty() ? null : meta;
    }
}
