package kubemoot.ai.mcpgateway.model;

import io.modelcontextprotocol.spec.McpSchema.CallToolResult;


/**
 * What a tool call to an MCP server came to: the server's result (which may itself be a tool error,
 * {@code isError}), or a failure the gateway reports in the server's place (an MCP error the server
 * answered with, a server it could not reach, a reply over the limit).
 *
 * @param result the server's answer, or null when {@code error} is set
 * @param error  the failure, or null when {@code result} is set
 */
public record ToolReply(CallToolResult result, Failure error) {

    /** A failure with the MCP error code the caller would see and the text for the agent. */
    public record Failure(int code, String message) { }

    public static ToolReply of(CallToolResult result) {
        return new ToolReply(result, null);
    }

    public static ToolReply failed(int code, String message) {
        return new ToolReply(null, new Failure(code, message));
    }

    /** A tool result that is an error with this text: the form every refusal the agent can read takes. */
    public static ToolReply toolError(String text) {
        return of(CallToolResult.builder().addTextContent(text).isError(true).build());
    }

    public boolean isFailure() {
        return error != null;
    }
}
