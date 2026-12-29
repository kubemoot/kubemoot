package kubemoot.ai.mcpgateway.model;

import java.util.List;

public record RegisterServerRequest(
    String name,
    String url,
    String transport,
    List<ToolOverride> toolOverrides,
    ServerCredential auth,
    CallerCredentialConfig callerCredential,
    Boolean crewToken,
    Boolean workspace
) {
    public RegisterServerRequest {
        if (name == null || name.isBlank()) {
            throw new IllegalArgumentException("Server name is required");
        }
        if (url == null || url.isBlank()) {
            throw new IllegalArgumentException("Server URL is required");
        }
        if (transport == null) {
            transport = "sse";
        }
        toolOverrides = toolOverrides == null ? List.of() : List.copyOf(toolOverrides);
        callerCredential = callerCredential == null ? CallerCredentialConfig.OFF : callerCredential;
        // The operator sends crewToken only when it is true; an absent field means no crew token.
        crewToken = Boolean.TRUE.equals(crewToken);
        workspace = Boolean.TRUE.equals(workspace);
    }

    /** A registration of a server that does not use the crew's workspace. */
    public RegisterServerRequest(String name, String url, String transport, List<ToolOverride> toolOverrides,
                                 ServerCredential auth, CallerCredentialConfig callerCredential, Boolean crewToken) {
        this(name, url, transport, toolOverrides, auth, callerCredential, crewToken, false);
    }

    /** A registration whose calls carry no crew token. */
    public RegisterServerRequest(String name, String url, String transport, List<ToolOverride> toolOverrides,
                                 ServerCredential auth, CallerCredentialConfig callerCredential) {
        this(name, url, transport, toolOverrides, auth, callerCredential, false);
    }

    public RegisterServerRequest(String name, String url, String transport, List<ToolOverride> toolOverrides,
                                 ServerCredential auth) {
        this(name, url, transport, toolOverrides, auth, null);
    }

    public RegisterServerRequest(String name, String url, String transport, List<ToolOverride> toolOverrides) {
        this(name, url, transport, toolOverrides, null);
    }

    public RegisterServerRequest(String name, String url, String transport) {
        this(name, url, transport, List.of(), null);
    }
}
