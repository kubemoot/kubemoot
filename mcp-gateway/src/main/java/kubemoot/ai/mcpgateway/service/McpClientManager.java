package kubemoot.ai.mcpgateway.service;

import kubemoot.ai.mcpgateway.logging.LogContent;
import io.modelcontextprotocol.client.McpAsyncClient;
import io.modelcontextprotocol.client.McpClient;
import org.springframework.ai.mcp.client.webflux.transport.WebClientStreamableHttpTransport;
import io.modelcontextprotocol.json.McpJsonDefaults;
import io.modelcontextprotocol.json.McpJsonMapper;
import io.modelcontextprotocol.spec.McpClientTransport;
import io.modelcontextprotocol.spec.McpError;
import io.modelcontextprotocol.spec.McpSchema;
import io.modelcontextprotocol.spec.McpTransportSessionNotFoundException;
import jakarta.annotation.PostConstruct;
import jakarta.annotation.PreDestroy;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.stereotype.Service;
import org.springframework.web.reactive.function.client.WebClient;
import org.springframework.web.reactive.function.client.WebClientRequestException;
import org.springframework.web.reactive.function.client.WebClientResponseException;
import reactor.core.publisher.Flux;
import reactor.core.publisher.Mono;
import reactor.core.publisher.Sinks;
import reactor.util.retry.Retry;
import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import kubemoot.ai.mcpgateway.config.McpWire;
import kubemoot.ai.mcpgateway.model.CallerCredentialConfig;
import kubemoot.ai.mcpgateway.model.CallerToken;
import kubemoot.ai.mcpgateway.model.CallerIdentity;
import kubemoot.ai.mcpgateway.model.FeedbackEntry;
import kubemoot.ai.mcpgateway.model.ServerCredential;
import kubemoot.ai.mcpgateway.model.ServerRegistration;
import kubemoot.ai.mcpgateway.model.ServerRegistration.ServerStatus;
import kubemoot.ai.mcpgateway.model.ToolCall;
import kubemoot.ai.mcpgateway.model.ToolInfo;
import kubemoot.ai.mcpgateway.model.ToolOverride;
import kubemoot.ai.mcpgateway.model.ToolReply;

import java.time.Clock;
import java.time.Duration;
import java.time.Instant;
import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.TreeMap;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.TimeoutException;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.Predicate;

/**
 * The gateway's side of MCP towards the tool servers: one session per registered server, opened
 * and spoken through the official MCP Java SDK (Streamable HTTP for {@code http} servers, SSE for
 * {@code sse} and {@code stdio} ones, which the mcp-bridge serves). The SDK does the protocol: the
 * handshake, the tool listing and the calls. What this class keeps is Kubemoot's own work around
 * the sessions: each server's state and the backoff after a failed connect, the rules for opening a
 * session again, a server's credential and a person's, argument rules, description overrides, the
 * reply limit and the feedback the operator reads.
 */
@Service
public class McpClientManager {

    private static final Logger log = LoggerFactory.getLogger(McpClientManager.class);
    private static final String OP_DISCOVER = "discover";
    private static final String TRANSPORT_STDIO = "stdio";
    private static final String TRANSPORT_SSE = "sse";
    private static final String DEFAULT_SSE_ENDPOINT = "/sse";
    private static final String DEFAULT_MCP_ENDPOINT = "/mcp";
    private static final String HTTP_PREFIX = "HTTP ";
    /** Safety net for a connect that never answers; the normal path ends long before. */
    private static final Duration CONNECT_DEADLINE = Duration.ofSeconds(60);
    /** Safety net for the handshake alone. */
    private static final Duration HANDSHAKE_DEADLINE = Duration.ofSeconds(30);
    /** Safety net for one call to a streamable HTTP server; the normal path ends when the server replies. */
    private static final Duration HTTP_REQUEST_DEADLINE = Duration.ofMinutes(5);
    private static final int JSON_RPC_INVALID_REQUEST = -32600;
    private static final int JSON_RPC_INTERNAL_ERROR = -32603;
    private static final int HTTP_SERVER_ERROR = 500;
    /** How long an SSE (stdio bridge) request waits for its reply on the stream; tests shorten it. */
    Duration replyTimeout = Duration.ofSeconds(30);

    private final McpGatewayProperties properties;
    private final WebClient.Builder webClientBuilder;
    private final McpJsonMapper jsonMapper = McpJsonDefaults.getMapper();
    private final Map<String, ServerRegistration> servers = new ConcurrentHashMap<>();
    /** The client builder of each server: its address and its own credential header, never another server's. */
    private final Map<String, WebClient.Builder> builders = new ConcurrentHashMap<>();
    /** The open SDK session of each server, by server ID. */
    private final Map<String, McpAsyncClient> sessions = new ConcurrentHashMap<>();
    // Header a server needs on every call, by server ID. In memory only, never listed or logged.
    private final Map<String, ServerCredential> credentials = new ConcurrentHashMap<>();
    // Servers whose tools/call carries the asking person's own token (mode Required), by server ID
    private final Map<String, CallerCredentialConfig> callerCredentials = new ConcurrentHashMap<>();
    // Servers whose tools/call carries the calling crew's projected token (a server that verifies it, as a
    // Moot's door does for calls between crews), by server ID.
    private final java.util.Set<String> crewTokenServers = ConcurrentHashMap.newKeySet();
    // The IDs of the servers that read or write the crew's workspace: their calls name a discussion folder
    private final java.util.Set<String> workspaceServers = ConcurrentHashMap.newKeySet();
    private final CallerCredentialCaller callerCredentialCaller;
    private final PersonToolLists personToolLists;
    // The MCP path per server ID: /mcp for a streamable server (or the path its URL ends in), /sse for an SSE one
    private final Map<String, String> endpoints = new ConcurrentHashMap<>();
    private final Map<String, List<ToolInfo>> serverTools = new ConcurrentHashMap<>();
    // Description overrides per server ID, applied to every tool list read from that server
    private final Map<String, List<ToolOverride>> serverOverrides = new ConcurrentHashMap<>();
    // Argument rules compiled from the same overrides, checked before a call is forwarded
    private final Map<String, ArgumentRules> serverRules = new ConcurrentHashMap<>();
    // When each server's tool list was last read (or a re-read started)
    private final Map<String, Instant> toolsListedAt = new ConcurrentHashMap<>();
    // Listings started per server; only the latest one may replace the cached tools
    private final Map<String, Long> listings = new ConcurrentHashMap<>();
    /** The connect a request started for a server; requests that arrive meanwhile wait on it. */
    private final Map<String, Mono<Void>> requestReconnects = new ConcurrentHashMap<>();
    // Feedback log: server ID → list of feedback entries (consumed and cleared by operator)
    private final Map<String, List<FeedbackEntry>> feedbackLog = new ConcurrentHashMap<>();
    // Told whenever the tools the gateway offers change, so the MCP server it runs stays in step
    private final List<Runnable> toolListeners = new CopyOnWriteArrayList<>();

    public McpClientManager(McpGatewayProperties properties, WebClient.Builder webClientBuilder,
                           ObjectMapper objectMapper) {
        this.properties = properties;
        this.webClientBuilder = webClientBuilder;
        this.callerCredentialCaller = new CallerCredentialCaller(properties, webClientBuilder, objectMapper);
        this.personToolLists = new PersonToolLists(properties.getPersonTools(), callerCredentialCaller,
            Clock.systemUTC());
    }

    @PostConstruct
    public void init() {
        // Register pre-configured servers from application.yaml
        for (McpGatewayProperties.ServerConfig config : properties.getServers()) {
            log.info("Registering pre-configured MCP server: {} at {}", config.getName(), config.getUrl());
            ServerRegistration registration = ServerRegistration.create(
                config.getName(),
                config.getUrl(),
                config.getTransport()
            );
            registerServerInternal(registration);
        }
    }

    @PreDestroy
    public void shutdown() {
        log.info("Shutting down MCP client connections");
        servers.values().forEach(server ->
            servers.put(server.id(), server.withStatus(ServerStatus.DISCONNECTED))
        );
        listings.clear();
        sessions.keySet().forEach(this::dropSession);
    }

    /** Calls {@code listener} whenever the tools the gateway offers (their names, texts or schemas) may have changed. */
    public void onToolsChanged(Runnable listener) {
        toolListeners.add(listener);
    }

    private void toolsChanged() {
        for (Runnable listener : toolListeners) {
            try {
                listener.run();
            } catch (RuntimeException e) {
                log.warn("A listener of tool changes failed: {}", LogContent.reason(e));
            }
        }
    }

    public ServerRegistration registerServer(String name, String url, String transport) {
        return registerServer(name, url, transport, List.of());
    }

    public ServerRegistration registerServer(String name, String url, String transport,
                                             List<ToolOverride> toolOverrides) {
        return registerServer(name, url, transport, toolOverrides, null);
    }

    public ServerRegistration registerServer(String name, String url, String transport,
                                             List<ToolOverride> toolOverrides, ServerCredential credential) {
        return registerServer(name, url, transport, toolOverrides, credential, null);
    }

    public ServerRegistration registerServer(String name, String url, String transport,
                                             List<ToolOverride> toolOverrides, ServerCredential credential,
                                             CallerCredentialConfig callerCredential) {
        return registerServer(name, url, transport, toolOverrides, credential, callerCredential, false);
    }

    /** As the registration with a caller credential, for a server whose calls name their discussion folder. */
    public ServerRegistration registerServer(String name, String url, String transport,
                                             List<ToolOverride> toolOverrides, ServerCredential credential,
                                             CallerCredentialConfig callerCredential, boolean workspace) {
        List<ToolOverride> overrides = toolOverrides == null ? List.of() : toolOverrides;
        requireHttpForPerPerson(transport, callerCredential);
        // Check if a server with the same name already exists
        ServerRegistration existing = findServerByName(name);
        if (existing != null) {
            // Server already registered - check if URL changed
            if (existing.url().equals(url) && !Objects.equals(credentials.get(existing.id()), credential)) {
                log.info("Server {} credential changed, re-registering", name);
                unregisterServer(existing.id());
            } else if (existing.url().equals(url)) {
                setWorkspace(existing.id(), workspace);
                List<ToolOverride> previous = setOverrides(existing.id(), overrides, name);
                if (!overrides.equals(previous)) {
                    log.info("Server {} tool overrides changed", name);
                    ToolOverrides.warnUnmatched(getToolsForServer(existing.id()), overrides, name);
                    toolsChanged();
                }
                if (callerCredential != null) {
                    setCallerCredential(existing.id(), callerCredential);
                }
                reconcileRegisteredServer(existing);
                return existing;
            } else {
                // URL changed, unregister old and register new
                log.info("Server {} URL changed from {} to {}, re-registering", name, existing.url(), url);
                unregisterServer(existing.id());
            }
        }

        log.info("Registering new MCP server: {} at {}", name, url);
        ServerRegistration registration = ServerRegistration.create(name, url, transport);
        setOverrides(registration.id(), overrides, name);
        setCallerCredential(registration.id(), callerCredential);
        // Before the server's tools can be listed or called, so no call of them escapes the folder rule.
        setWorkspace(registration.id(), workspace);
        if (credential != null) {
            credentials.put(registration.id(), credential);
        }
        registerServerInternal(registration);
        return registration;
    }

    /**
     * The operator re-registers every server on each reconcile; the server's state decides
     * what that does. A server whose session was lost (its stream ended, as when its pod is
     * replaced), whose last connect failed, or that has no tools is connected again, which
     * re-lists its tools. A connected server whose tool list is older than the safety-net
     * age is re-listed in place. Anything else is left alone.
     */
    private void reconcileRegisteredServer(ServerRegistration existing) {
        if (claimReconnect(existing.id())) {
            log.info("Server {} lost its session or has no tools, reconnecting to re-list its tools",
                existing.name());
            connectToServer(existing.id());
        } else if (isToolListOld(existing.id())) {
            log.info("Tool list of {} is older than {}, re-listing", existing.name(),
                properties.getToolListMaxAge());
            refreshTools(existing.id());
        } else {
            log.debug("Server {} already registered with same URL and connected", existing.name());
        }
    }

    /**
     * Atomically move a server that needs a new connection to CONNECTING, so a burst of
     * re-registrations starts one connect, not one each.
     */
    private boolean claimReconnect(String serverId) {
        return claimReconnect(serverId, this::needsReconnect);
    }

    private boolean claimReconnect(String serverId, Predicate<ServerRegistration> wanted) {
        AtomicBoolean claimed = new AtomicBoolean(false);
        servers.computeIfPresent(serverId, (id, server) -> {
            if (!wanted.test(server)) {
                return server;
            }
            claimed.set(true);
            return server.withStatus(ServerStatus.CONNECTING);
        });
        return claimed.get();
    }

    private boolean needsReconnect(ServerRegistration server) {
        return switch (server.status()) {
            case DISCONNECTED, ERROR -> true;
            case CONNECTED -> getToolsForServer(server.id()).isEmpty();
            case UNKNOWN, CONNECTING -> false; // a connect is under way
        };
    }

    private boolean isToolListOld(String serverId) {
        Instant listedAt = toolsListedAt.get(serverId);
        return listedAt != null
            && listedAt.plus(properties.getToolListMaxAge()).isBefore(Instant.now());
    }
    /**
     * Re-list a server's tools and replace the cached list. Uses the current session, or
     * opens one when there is none. An empty or failed read keeps the tools already known
     * and marks the server ERROR, so the next re-registration connects again.
     */
    void refreshTools(String serverId) {
        if (!servers.containsKey(serverId)) {
            return;
        }
        toolsListedAt.put(serverId, Instant.now());
        long listing = startListing(serverId);
        discoverToolsInternal(serverId, true)
            .timeout(CONNECT_DEADLINE)
            .filter(tools -> isLatestListing(serverId, listing))
            .subscribe(
                tools -> applyRefreshedTools(serverId, tools),
                error -> {
                    log.warn("Re-listing tools of {} failed: {}", serverId, LogContent.reason(error));
                    if (isLatestListing(serverId, listing)) {
                        setFailed(serverId, failureText(error));
                    }
                });
    }

    /** Start a listing; a reply to an older listing that arrives later is ignored. */
    private long startListing(String serverId) {
        return listings.merge(serverId, 1L, Long::sum);
    }

    private boolean isLatestListing(String serverId, long listing) {
        boolean latest = listings.getOrDefault(serverId, 0L) == listing;
        if (!latest) {
            log.debug("Ignoring an older tool listing of {}", serverId);
        }
        return latest;
    }

    private void applyRefreshedTools(String serverId, List<ToolInfo> tools) {
        ServerRegistration server = servers.get(serverId);
        if (server == null) {
            return;
        }
        if (tools.isEmpty()) {
            log.warn("Re-listing {} returned no tools, keeping the {} known", server.name(),
                getToolsForServer(serverId).size());
            setFailed(serverId, "the server listed no tools");
            return;
        }
        List<ToolInfo> previous = serverTools.put(serverId, tools);
        ToolOverrides.warnUnmatched(tools, serverOverrides.get(serverId), server.name());
        setStatus(serverId, ServerStatus.CONNECTED);
        toolsChanged();
        log.info("Re-listed {}: {} tools (was {})", server.name(), tools.size(),
            previous == null ? 0 : previous.size());
        recordFeedback(FeedbackEntry.success(server.name(), serverId, OP_DISCOVER, tools.size()));
    }
    /**
     * Open a new session after the old one was lost. A new session can reach a new server
     * process behind the same URL (a replaced pod) whose tool set differs, so the tools
     * are re-listed once the session is open.
     */
    private Mono<Void> reinitialize(String serverId) {
        // CONNECTING keeps a concurrent re-registration from opening a second session
        // that would replace this one under the call waiting on it.
        return Mono.defer(() -> {
                setStatus(serverId, ServerStatus.CONNECTING);
                return initializeConnection(serverId);
            })
            .timeout(CONNECT_DEADLINE)
            .doOnSuccess(ignored -> refreshTools(serverId))
            .doOnError(error -> setFailed(serverId, failureText(error)))
            // A caller that gives up mid-way leaves no connect under way.
            .doOnCancel(() -> setStatus(serverId, ServerStatus.ERROR));
    }

    private void setStatus(String serverId, ServerStatus status) {
        servers.computeIfPresent(serverId, (id, s) -> s.withStatus(status));
    }

    /**
     * Mark a server ERROR with the reason its connect failed. The failure also holds the next
     * request-started connect back by a backoff that grows with each consecutive failure and
     * ends when the server is CONNECTED.
     */
    private void setFailed(String serverId, String reason) {
        servers.computeIfPresent(serverId, (id, s) ->
            s.withFailure(reason, properties.getReconnect().backoffAfter(s.failedConnects() + 1)));
    }

    private static String failureText(Throwable error) {
        String reason = LogContent.reason(error);
        return reason == null || reason.isBlank() ? error.getClass().getSimpleName() : reason;
    }

    /** The server is ERROR or DISCONNECTED and its backoff after the last failed connect has not ended. */
    private static boolean isBackingOff(ServerRegistration server) {
        return isDown(server) && server.nextConnectAt() != null && Instant.now().isBefore(server.nextConnectAt());
    }

    private static Throwable backingOff(ServerRegistration server) {
        long seconds = Math.max(1, Duration.between(Instant.now(), server.nextConnectAt()).toSeconds() + 1);
        return new IllegalStateException(server.statusReason() + " (the gateway connects again in about "
            + seconds + "s)");
    }

    /**
     * A status that means the session is gone and a new one must be opened. The mcp-bridge
     * (stdio) answers 400 for a session it does not know and 503 while its MCP server is
     * not connected; a streamable HTTP server answers 404 as the MCP transport specifies,
     * or 400/401 in older servers.
     */
    static boolean isSessionLost(ServerRegistration server, int statusCode) {
        if (TRANSPORT_STDIO.equalsIgnoreCase(server.transport())) {
            return statusCode == 400 || statusCode == 503;
        }
        return statusCode == 400 || statusCode == 401 || statusCode == 404;
    }

    /**
     * Find a server by name.
     */
    private ServerRegistration findServerByName(String name) {
        return servers.values().stream()
            .filter(s -> s.name().equals(name))
            .findFirst()
            .orElse(null);
    }

    private static boolean isStreamableHttp(String transport) {
        return "http".equalsIgnoreCase(transport) || "streamable-http".equalsIgnoreCase(transport);
    }

    private static boolean isSse(String transport) {
        return TRANSPORT_STDIO.equalsIgnoreCase(transport) || TRANSPORT_SSE.equalsIgnoreCase(transport);
    }

    private void registerServerInternal(ServerRegistration registration) {
        servers.put(registration.id(), registration);

        String baseUrl = registration.url();
        String endpoint = DEFAULT_MCP_ENDPOINT;
        if (isSse(registration.transport())) {
            endpoint = DEFAULT_SSE_ENDPOINT;
        } else if (Urls.endsWithMcp(baseUrl)) {
            String slash = baseUrl.endsWith("/") ? "/" : "";
            baseUrl = baseUrl.substring(0, baseUrl.length() - "/mcp".length() - slash.length());
            endpoint = DEFAULT_MCP_ENDPOINT + slash;
        }
        endpoints.put(registration.id(), endpoint);
        // A per-server clone, so a default header never reaches another server. Redirects are not
        // followed (Reactor Netty default), so the header is never re-sent to another host.
        WebClient.Builder builder = webClientBuilder.clone().baseUrl(baseUrl)
            .filter(HttpOutcome.recorder(properties.maxResponseBytes()));
        ServerCredential credential = credentials.get(registration.id());
        if (credential != null) {
            builder.defaultHeaders(headers -> headers.set(credential.header(), credential.value()));
        }
        builders.put(registration.id(), builder);

        // Start connection attempt
        connectToServer(registration.id());
    }

    public void unregisterServer(String serverId) {
        servers.remove(serverId);
        builders.remove(serverId);
        credentials.remove(serverId);
        callerCredentials.remove(serverId);
        crewTokenServers.remove(serverId);
        workspaceServers.remove(serverId);
        personToolLists.evictServer(serverId);
        endpoints.remove(serverId);
        boolean hadTools = serverTools.remove(serverId) != null;
        serverOverrides.remove(serverId);
        serverRules.remove(serverId);
        toolsListedAt.remove(serverId);
        listings.remove(serverId);
        dropSession(serverId);
        log.info("Unregistered MCP server: {}", serverId);
        if (hadTools) {
            toolsChanged();
        }
    }

    // ---- sessions ------------------------------------------------------------------------------

    /** Forget a server's session and close it in the background (the SDK ends the server's session too). */
    private void dropSession(String serverId) {
        McpAsyncClient dropped = sessions.remove(serverId);
        if (dropped != null) {
            closeQuietly(dropped);
        }
    }

    /**
     * Forget and close the session that failed, and only that one: a newer session a concurrent request
     * already opened for the server stays. A failed session that is not the server's current one is
     * closed all the same.
     */
    void dropSession(String serverId, McpAsyncClient failed) {
        if (failed != null) {
            sessions.remove(serverId, failed);
            closeQuietly(failed);
        }
    }

    /**
     * Drops the session that failed and connects anew, unless a concurrent request already replaced it:
     * then the server has a session that did not fail, and the request uses it. The one request whose
     * remove succeeds is the one that reconnects, so two failures never open a third session.
     */
    Mono<Void> replaceSession(String serverId, McpAsyncClient failed) {
        boolean removed = failed != null && sessions.remove(serverId, failed);
        if (failed != null) {
            closeQuietly(failed);
        }
        return failed != null && !removed ? Mono.empty() : reconnectForRequest(serverId);
    }

    private static void closeQuietly(McpAsyncClient client) {
        client.closeGracefully().timeout(Duration.ofSeconds(5)).onErrorComplete().subscribe();
    }

    /**
     * A request that finds its connection closed by the remote side is sent once more on a new
     * connection. Only the handshake and the tool listing use this: they read state and change
     * nothing, so a second send is harmless. A tool call does not: the server may have received
     * and run the call before the connection dropped, and a second send would run it twice. A
     * second reset in a row is reported as the error it is.
     */
    private static final Retry RETRY_ONCE_ON_RESET = Retry.max(1)
        .filter(ConnectionFailures::isConnectionReset)
        .onRetryExhaustedThrow((spec, signal) -> signal.failure());

    private Mono<Void> initializeConnection(String serverId) {
        ServerRegistration server = servers.get(serverId);
        WebClient.Builder builder = builders.get(serverId);
        if (builder == null || server == null) {
            return Mono.error(new IllegalStateException("No client for server: " + serverId));
        }
        return Mono.defer(() -> openSession(serverId, server, builder))
            .retryWhen(RETRY_ONCE_ON_RESET)
            .then();
    }

    /** Opens a new SDK session (the handshake) and makes it the server's one session, closing the one it replaces. */
    private Mono<McpAsyncClient> openSession(String serverId, ServerRegistration server, WebClient.Builder builder) {
        Sinks.One<Throwable> streamFailed = Sinks.one();
        McpAsyncClient[] opening = new McpAsyncClient[1];
        McpAsyncClient client = newClient(serverId, server, builder, opening, streamFailed);
        opening[0] = client;
        HttpOutcome outcome = new HttpOutcome();
        Mono<McpAsyncClient> handshake = outcome.guard(client.initialize()).thenReturn(client)
            .contextWrite(context -> context.put(HttpOutcome.KEY, outcome));
        // An SSE stream that fails before the handshake ends it at once; the deadline is the safety net.
        Mono<McpAsyncClient> failedStream = streamFailed.asMono().flatMap(Mono::<McpAsyncClient>error);
        return Mono.firstWithSignal(handshake, failedStream)
            .timeout(HANDSHAKE_DEADLINE)
            .doOnNext(opened -> {
                McpAsyncClient replaced = sessions.put(serverId, opened);
                if (replaced != null && replaced != opened) {
                    closeQuietly(replaced);
                }
            })
            .doOnError(e -> closeQuietly(client));
    }

    private McpAsyncClient newClient(String serverId, ServerRegistration server, WebClient.Builder builder,
            McpAsyncClient[] opening, Sinks.One<Throwable> streamFailed) {
        String endpoint = endpoints.getOrDefault(serverId, DEFAULT_MCP_ENDPOINT);
        McpClientTransport transport;
        Duration requestTimeout;
        if (isSse(server.transport())) {
            // The bridge serves SSE: the stream carries every reply, and its end ends the session.
            transport = new ObservedSseTransport(builder, jsonMapper, endpoint, failure -> {
                streamFailed.tryEmitValue(failure == null
                    ? new IllegalStateException("the SSE stream closed") : failure);
                onSseStreamEnded(serverId, opening[0], failure == null ? "closed" : "failed: " + failure.getMessage());
            });
            requestTimeout = replyTimeout;
        } else {
            transport = WebClientStreamableHttpTransport.builder(builder)
                .jsonMapper(jsonMapper).endpoint(endpoint).build();
            requestTimeout = HTTP_REQUEST_DEADLINE;
        }
        return McpClient.async(transport)
            .clientInfo(new McpSchema.Implementation(McpWire.GATEWAY_NAME, McpWire.version()))
            .requestTimeout(requestTimeout)
            .initializationTimeout(HANDSHAKE_DEADLINE)
            .toolsChangeConsumer(tools -> Mono.fromRunnable(() -> onToolsListChanged(serverId, tools)))
            .build();
    }

    /**
     * The SSE stream to a stdio server ended: the bridge or its pod went away, so the
     * session is gone and the server behind the URL may come back with other tools. Mark
     * the server DISCONNECTED; the next tool call or re-registration opens a new session
     * and re-lists. A stream that a newer session already replaced changes nothing.
     */
    void onSseStreamEnded(String serverId, Object stream, String how) {
        if (stream == null || !sessions.remove(serverId, stream)) {
            return;
        }
        setStatus(serverId, ServerStatus.DISCONNECTED);
        ServerRegistration server = servers.get(serverId);
        log.warn("SSE stream to {} {}; its tools are re-listed with the next session",
            server == null ? serverId : server.name(), how);
    }

    /** The server announced that its tool list changed; the SDK listed it again, so take the new list. */
    void onToolsListChanged(String serverId, List<McpSchema.Tool> listed) {
        ServerRegistration server = servers.get(serverId);
        if (server == null) {
            return;
        }
        log.info("{} announced that its tool list changed, re-listing", server.name());
        toolsListedAt.put(serverId, Instant.now());
        // The announced list is the newest: a re-listing still in flight must not overwrite it.
        startListing(serverId);
        applyRefreshedTools(serverId, toToolInfos(listed, serverId, server));
    }

    // ---- discovery -----------------------------------------------------------------------------

    private static List<ToolInfo> toToolInfos(List<McpSchema.Tool> listed, String serverId, ServerRegistration server) {
        return listed == null ? Collections.emptyList()
            : listed.stream().map(tool -> toToolInfo(tool, serverId, server)).toList();
    }

    private static ToolInfo toToolInfo(McpSchema.Tool tool, String serverId, ServerRegistration server) {
        return new ToolInfo(tool.name(), tool.description(), tool.inputSchema() == null ? Map.of() : tool.inputSchema(),
            serverId, server.name(), annotationsOf(tool.annotations()));
    }

    /** The tool's MCP annotations as the server sent them, or null when it sent none. */
    private static Map<String, Object> annotationsOf(McpSchema.ToolAnnotations annotations) {
        if (annotations == null) {
            return null;
        }
        var map = new LinkedHashMap<String, Object>();
        putIfPresent(map, "title", annotations.title());
        putIfPresent(map, "readOnlyHint", annotations.readOnlyHint());
        putIfPresent(map, "destructiveHint", annotations.destructiveHint());
        putIfPresent(map, "idempotentHint", annotations.idempotentHint());
        putIfPresent(map, "openWorldHint", annotations.openWorldHint());
        putIfPresent(map, "returnDirect", annotations.returnDirect());
        return annotationsOf(map);
    }

    private static void putIfPresent(Map<String, Object> map, String key, Object value) {
        if (value != null) {
            map.put(key, value);
        }
    }

    /** The annotations of a tool entry that carries them, or null when it carries none. */
    @SuppressWarnings("unchecked")
    static Map<String, Object> annotationsOf(Map<String, Object> toolMap) {
        Object annotations = toolMap.get("annotations");
        return annotations instanceof Map<?, ?> m && !m.isEmpty() ? (Map<String, Object>) m : null;
    }

    private Mono<List<ToolInfo>> discoverTools(String serverId) {
        return discoverToolsInternal(serverId, true);
    }

    private Mono<List<ToolInfo>> discoverToolsInternal(String serverId, boolean allowRetry) {
        ServerRegistration server = servers.get(serverId);
        if (server == null) {
            return Mono.just(Collections.emptyList());
        }
        McpAsyncClient client = sessions.get(serverId);
        if (client == null) {
            if (allowRetry) {
                log.info("No open session for {}, opening one", server.name());
                return initializeConnection(serverId)
                    .then(Mono.defer(() -> discoverToolsInternal(serverId, false)));
            }
            log.warn("No session for server {}", serverId);
            return Mono.just(Collections.emptyList());
        }
        log.info("Discovering tools for {}", server.name());
        HttpOutcome outcome = new HttpOutcome();
        outcome.sentOn(client);
        return outcome.guard(client.listTools())
            .map(listed -> toToolInfos(listed.tools(), serverId, server))
            .contextWrite(context -> context.put(HttpOutcome.KEY, outcome))
            .retryWhen(RETRY_ONCE_ON_RESET)
            .onErrorResume(e -> {
                // A listing changes nothing, so a 500 on a held session is safe to send again on a new session.
                if (allowRetry && (isSessionLost(server, e, outcome) || isServerErrorOnHeldSession(server, outcome))) {
                    log.warn("Session error ({}) during tool discovery for {}, opening a new session",
                        outcome.status(), server.name());
                    dropSession(serverId, client);
                    return initializeConnection(serverId)
                        .then(Mono.defer(() -> discoverToolsInternal(serverId, false)));
                }
                log.error("Error discovering tools for {}: {}", serverId,
                    ResponseLimit.describe(e, properties.maxResponseBytes()));
                return Mono.just(Collections.<ToolInfo>emptyList());
            });
    }

    // ---- calls ---------------------------------------------------------------------------------

    /**
     * Forward a tool call to a backend server. A call that breaks one of the server's argument
     * rules (see {@link ArgumentRules}) is answered with the rule's message as a tool error and is
     * not forwarded.
     */
    public Mono<ToolReply> callTool(String serverId, ToolCall call) {
        return callTool(serverId, call, null);
    }

    /**
     * As {@link #callTool(String, ToolCall)}, for a call made for the person {@code caller}
     * names. A call to a server in caller-credential mode Required is made with that
     * person's own leased token by {@link CallerCredentialCaller}, never with the server's registered
     * credential, and is refused without an upstream call when there is no lease. A call to a
     * server in mode Off with {@code relayContext} keeps the server's own credential and carries
     * the two ids in its {@code _meta}.
     */
    public Mono<ToolReply> callTool(String serverId, ToolCall original, CallerIdentity caller) {
        ToolReply refusal = refuseBrokenRule(serverId, original);
        if (refusal != null) {
            return Mono.just(refusal);
        }
        ToolCall call = original;
        CallerCredentialConfig perPerson = callerCredentials.get(serverId);
        ServerRegistration target = servers.get(serverId);
        if (perPerson != null && perPerson.required() && target != null) {
            return callerCredentialCaller.call(callEndpoint(target), perPerson, call, caller);
        }
        if (perPerson != null && caller != null) {
            // Mode Off with relayContext: the ids only, never a token; the server's own credential is used.
            call = call.withContext(caller);
        }
        return forward(serverId, call, true);
    }

    /** Whether calls to the server carry the calling crew's projected token. */
    public void setCrewToken(String serverId, boolean carried) {
        if (carried) {
            crewTokenServers.add(serverId);
        } else {
            crewTokenServers.remove(serverId);
        }
    }

    /**
     * As {@link #callTool(String, ToolCall, CallerIdentity)}, for a call made by a crew's agent that presented
     * its projected token. A server registered to take that token is called with it on a session of its own, and
     * with no other credential; a call to it that carries no token is refused without an upstream call. Any other
     * server is called as before, and the token goes no further.
     */
    public Mono<ToolReply> callTool(String serverId, ToolCall call, CallerIdentity caller, CallerToken crewToken) {
        ServerRegistration target = servers.get(serverId);
        if (!crewTokenServers.contains(serverId) || target == null) {
            return callTool(serverId, call, caller);
        }
        if (crewToken == null) {
            return Mono.just(ToolReply.toolError("This tool needs the calling crew's identity and the call carried "
                + "none: it works only from inside a crew's discussion."));
        }
        return callerCredentialCaller.callWithCrewToken(callEndpoint(target), crewToken, call);
    }

    /** The streamable-HTTP endpoint of a server, as the shared client reaches it: the URL when it ends in /mcp, else with /mcp added. */
    private static String callEndpoint(ServerRegistration server) {
        String url = server.url();
        return Urls.endsWithMcp(url) ? url : Urls.trimTrailingSlashes(url) + "/mcp";
    }

    private static void requireHttpForPerPerson(String transport, CallerCredentialConfig config) {
        if (config != null && config.required() && !isStreamableHttp(transport)) {
            throw new IllegalArgumentException("callerCredential mode Required needs transport http");
        }
    }

    private void setCallerCredential(String serverId, CallerCredentialConfig config) {
        CallerCredentialConfig previous;
        if (config != null && (config.required() || config.relayContext())) {
            previous = callerCredentials.put(serverId, config);
        } else {
            previous = callerCredentials.remove(serverId);
        }
        if (previous != null && !previous.equals(config)) {
            personToolLists.evictServer(serverId);
            toolsChanged();
        }
    }

    /** The tool error for a call that breaks an argument rule of the server, else null. */
    private ToolReply refuseBrokenRule(String serverId, ToolCall call) {
        return serverRules.getOrDefault(serverId, ArgumentRules.none()).check(call.name(), call.arguments())
            .map(message -> {
                log.info("Refused call to {} before forwarding: an argument rule matched", call.name());
                return ToolReply.toolError(message);
            })
            .orElse(null);
    }

    /**
     * Forward with retry support. A lost session is opened again and the call sent once more
     * (the server did not run it); a refused connection likewise.
     */
    private Mono<ToolReply> forward(String serverId, ToolCall call, boolean allowRetry) {
        ServerRegistration server = servers.get(serverId);
        if (server == null || !builders.containsKey(serverId)) {
            return Mono.just(ToolReply.failed(JSON_RPC_INVALID_REQUEST, "Server not found: " + serverId));
        }

        if (allowRetry) {
            Mono<Void> connecting = connectForRequest(serverId);
            if (connecting != null) {
                return connecting.then(Mono.defer(() -> forward(serverId, call, false)))
                    .onErrorResume(e -> unreachable(e));
            }
        }

        McpAsyncClient client = sessions.get(serverId);
        if (client == null) {
            if (allowRetry) {
                log.info("No open session for {}, opening one", server.name());
                return reconnectAndResend(serverId, call, null);
            }
            return Mono.just(ToolReply.failed(JSON_RPC_INVALID_REQUEST, "No session for server"));
        }

        log.debug("Forwarding call to {}", server.name());
        HttpOutcome outcome = new HttpOutcome();
        outcome.sentOn(client);
        return outcome.guard(client.callTool(
                new McpSchema.CallToolRequest(call.name(), call.arguments(), call.metaOrNull())))
            .map(ToolReply::of)
            .contextWrite(context -> context.put(HttpOutcome.KEY, outcome))
            .onErrorResume(e -> recoverForwardError(e, outcome, serverId, server, call, allowRetry));
    }

    /**
     * A failed forward. An MCP error the server answered with goes to the caller as it is. A lost
     * session, or a streamable server's 500 on a session the gateway holds, opens a new session; the
     * call is sent again only when the server did not run it. A transport failure marks the server
     * ERROR. A refused connection or, over SSE only, a reply timeout is retried once after a
     * reconnect when a retry is allowed; any other error, such as a reset after the request was
     * sent, is returned to the caller so a tool call never runs twice.
     */
    private Mono<ToolReply> recoverForwardError(Throwable e, HttpOutcome outcome, String serverId,
            ServerRegistration server, ToolCall call, boolean allowRetry) {
        if (e instanceof McpError answered) {
            return Mono.just(ToolReply.failed(answered.getJsonRpcError().code(), answered.getJsonRpcError().message()));
        }
        log.warn("Error forwarding request to {}: {}", serverId, LogContent.reason(e));
        if (ResponseLimit.isExceeded(e)) {
            return Mono.just(responseTooLarge(serverId, outcome.declaredBytes()));
        }
        if (allowRetry && isSessionLost(server, e, outcome)) {
            log.warn("Session error ({}) for server {}", outcome.status(), server.name());
            return reconnectAndResend(serverId, call, outcome.client());
        }
        if (allowRetry && isServerErrorOnHeldSession(server, outcome)) {
            log.warn("Server error ({}) on the session of server {}", outcome.status(), server.name());
            return reopenSessionAfterServerError(serverId, outcome);
        }
        if (outcome.status() != 0) {
            return Mono.just(ToolReply.failed(JSON_RPC_INTERNAL_ERROR,
                HTTP_PREFIX + outcome.status() + ": " + (outcome.body().isEmpty() ? "Unknown error" : outcome.body())));
        }
        return recoverTransportError(e, serverId, server, call, outcome, allowRetry);
    }

    private Mono<ToolReply> recoverTransportError(Throwable e, String serverId, ServerRegistration server,
            ToolCall call, HttpOutcome outcome, boolean allowRetry) {
        if (hasCause(e, WebClientRequestException.class)) {
            setFailed(serverId, failureText(e));
        }
        boolean replayOnTimeout = isSse(server.transport());
        boolean retryable = (replayOnTimeout && hasCause(e, TimeoutException.class)) || ConnectionFailures.isConnectRefused(e);
        if (allowRetry && retryable) {
            return reconnectAndResend(serverId, call, outcome.client());
        }
        return Mono.just(ToolReply.failed(JSON_RPC_INTERNAL_ERROR, "Internal error: " + e.getMessage()));
    }

    /** True when the failure, or a cause of it, is a {@code type}. */
    private static boolean hasCause(Throwable failure, Class<? extends Throwable> type) {
        for (Throwable t = failure; t != null; t = t.getCause() == t ? null : t.getCause()) {
            if (type.isInstance(t)) {
                return true;
            }
        }
        return false;
    }

    /**
     * The server's session is gone: the SDK saw the server not know it, or the server answered with a
     * status that means so (see {@link #isSessionLost(ServerRegistration, int)}).
     */
    private static boolean isSessionLost(ServerRegistration server, Throwable e, HttpOutcome outcome) {
        return hasCause(e, McpTransportSessionNotFoundException.class)
            || (outcome.status() != 0 && isSessionLost(server, outcome.status()));
    }

    /**
     * A streamable HTTP gateway in front of a restarted server (agentgateway) answers 500 where
     * the MCP transport specifies 404. On a session the gateway holds, a 500 opens a new session
     * so the next call works. Unlike a 404, a 500 does not say the call did not run, so the call
     * itself is never sent twice.
     */
    private static boolean isServerErrorOnHeldSession(ServerRegistration server, HttpOutcome outcome) {
        return outcome.sessionHeld() && outcome.status() == HTTP_SERVER_ERROR && !isSse(server.transport());
    }

    private Mono<ToolReply> reopenSessionAfterServerError(String serverId, HttpOutcome outcome) {
        int statusCode = outcome.status();
        return replaceSession(serverId, outcome.client())
            .then(Mono.just(ToolReply.failed(JSON_RPC_INTERNAL_ERROR, HTTP_PREFIX + statusCode
                + ": the server failed the call; it is not sent again because it may have run")))
            .onErrorResume(e -> unreachable(e));
    }

    /**
     * The one retry a lost session or a failed connection gets: drop the dead session, connect
     * (shared with every request waiting on the same server) and send the call once more, with no
     * further retry.
     */
    private Mono<ToolReply> reconnectAndResend(String serverId, ToolCall call, McpAsyncClient failed) {
        return replaceSession(serverId, failed)
            .then(Mono.defer(() -> forward(serverId, call, false)))
            .onErrorResume(e -> unreachable(e));
    }

    private static Mono<ToolReply> unreachable(Throwable e) {
        String reason = e.getMessage() == null ? e.getClass().getSimpleName() : e.getMessage();
        return Mono.just(ToolReply.failed(JSON_RPC_INTERNAL_ERROR, "Server not reachable: " + reason));
    }

    /**
     * The connect to wait for before forwarding: the one already started for a request, a
     * new one when the server is DISCONNECTED or ERROR, or null when the server is usable.
     * A server that is connected but lists no tools is left to re-registration, so a server
     * with no tools by design is not reconnected by every request.
     */
    private Mono<Void> connectForRequest(String serverId) {
        Mono<Void> pending = requestReconnects.get(serverId);
        if (pending != null) {
            return pending;
        }
        ServerRegistration server = servers.get(serverId);
        if (server != null && isBackingOff(server)) {
            return Mono.error(backingOff(server));
        }
        return claimReconnect(serverId, McpClientManager::isDown) ? reconnectForRequest(serverId) : null;
    }

    private static boolean isDown(ServerRegistration server) {
        return server.status() == ServerStatus.DISCONNECTED || server.status() == ServerStatus.ERROR;
    }

    /** One connect per server at a time; every request that needs it waits on the same one. */
    private Mono<Void> reconnectForRequest(String serverId) {
        return requestReconnects.computeIfAbsent(serverId, id -> {
            log.info("Server {} is not connected, connecting before forwarding the request", id);
            return reinitialize(id).doFinally(signal -> requestReconnects.remove(id)).share();
        });
    }

    /** The tool error for a reply over the limit; a negative size means the server did not declare one. */
    private ToolReply responseTooLarge(String serverId, long sizeBytes) {
        ServerRegistration server = servers.get(serverId);
        String name = server != null ? server.name() : serverId;
        int limit = properties.maxResponseBytes();
        log.warn("Reply from {} over the {} byte limit (size {}); answering the caller with an error",
            name, limit, sizeBytes);
        return ToolReply.failed(ResponseLimit.ERROR_CODE, ResponseLimit.message(name, sizeBytes, limit));
    }


    public List<ServerRegistration> listServers() {
        return new ArrayList<>(servers.values());
    }

    public ServerRegistration getServer(String serverId) {
        return servers.get(serverId);
    }

    /**
     * Stores a server's overrides and returns the previous ones. The argument rules are compiled
     * only when the overrides changed (the operator re-registers on every reconcile), and a rule
     * that could not be used is logged and counted by {@link ArgumentRules}.
     */
    private List<ToolOverride> setOverrides(String serverId, List<ToolOverride> overrides, String serverName) {
        List<ToolOverride> previous = serverOverrides.put(serverId, overrides);
        serverRules.compute(serverId, (id, rules) ->
            rules == null || previous == null || !previous.equals(overrides)
                ? ArgumentRules.compile(overrides, serverName)
                : rules);
        return previous;
    }

    /** Every server's tools, with each server's description overrides applied. */
    public List<ToolInfo> getAllTools() {
        return serverTools.keySet().stream()
            .flatMap(id -> getToolsForServer(id).stream())
            .toList();
    }

    /**
     * The server's tools as agents see them: upstream tools with description overrides applied. A
     * tool of a server whose calls carry the person's credential is marked {@code perPerson}: this
     * shared list does not say whether a given person may use it (see {@link #getToolsFor}).
     */
    public List<ToolInfo> getToolsForServer(String serverId) {
        List<ToolInfo> tools = ToolOverrides.apply(serverTools.getOrDefault(serverId, Collections.emptyList()),
            serverOverrides.get(serverId));
        List<ToolInfo> marked = usesWorkspace(serverId) ? tools.stream().map(ToolInfo::asWorkspace).toList() : tools;
        return listsPerPerson(serverId) ? marked.stream().map(ToolInfo::asPerPerson).toList() : marked;
    }

    /** Records whether the server reads or writes the crew's workspace, as the operator registers it. */
    public void setWorkspace(String serverId, boolean workspace) {
        if (workspace) {
            workspaceServers.add(serverId);
        } else {
            workspaceServers.remove(serverId);
        }
    }

    /** Whether a call of the server's tools must name the discussion folder it runs in. */
    public boolean usesWorkspace(String serverId) {
        return workspaceServers.contains(serverId);
    }

    private boolean listsPerPerson(String serverId) {
        CallerCredentialConfig config = callerCredentials.get(serverId);
        return config != null && config.required();
    }

    /**
     * The tools one person may use: every server's tools, except that for a server whose calls
     * carry the person's credential, only the tools that server offers that person's own token
     * (see {@link PersonToolLists}), less any the MCPServer declares need scopes the person's
     * connection lacks. A person with no token, or one the service refuses, gets none of that
     * server's tools; the shared list is never used in their place. The person is the one the
     * credential broker verifies for the conversation, not anyone the request names.
     */
    public Mono<List<ToolInfo>> getToolsFor(CallerIdentity who) {
        return Flux.fromIterable(List.copyOf(serverTools.keySet()))
            .flatMapSequential(id -> toolsOfServerFor(id, who))
            .collectList();
    }

    private Flux<ToolInfo> toolsOfServerFor(String serverId, CallerIdentity who) {
        List<ToolInfo> overridden = ToolOverrides.apply(serverTools.getOrDefault(serverId, Collections.emptyList()),
            serverOverrides.get(serverId));
        List<ToolInfo> shared = usesWorkspace(serverId)
            ? overridden.stream().map(ToolInfo::asWorkspace).toList() : overridden;
        CallerCredentialConfig config = callerCredentials.get(serverId);
        ServerRegistration server = servers.get(serverId);
        if (config == null || !config.required() || server == null) {
            return Flux.fromIterable(shared);
        }
        return personToolLists.allowedTools(serverId, callEndpoint(server), config, who)
            .flatMapMany(allowed -> Flux.fromIterable(shared.stream()
                .filter(tool -> allowed.contains(tool.name())).toList()));
    }

    /**
     * The one place a tool call is matched to a server. A call names the server (its registered
     * name) and the tool, and goes only to that server. With no server named, the tool must be
     * offered by exactly one server: a name several servers offer is ambiguous and is never
     * routed, so a call cannot reach a server its caller did not mean.
     */
    public ToolResolution resolveTool(String serverName, String toolName) {
        boolean named = serverName != null && !serverName.isBlank();
        Map<String, String> offeredBy = new TreeMap<>();
        for (Map.Entry<String, List<ToolInfo>> entry : serverTools.entrySet()) {
            String name = serverNameOf(entry.getKey());
            if ((!named || name.equals(serverName))
                    && entry.getValue().stream().anyMatch(tool -> tool.name().equals(toolName))) {
                offeredBy.put(name, entry.getKey());
            }
        }
        if (offeredBy.size() == 1) {
            var only = offeredBy.entrySet().iterator().next();
            return ToolResolution.found(only.getValue(), toolName, only.getKey());
        }
        return offeredBy.isEmpty()
            ? ToolResolution.notFound(toolName)
            : ToolResolution.ambiguous(toolName, List.copyOf(offeredBy.keySet()));
    }

    private String serverNameOf(String serverId) {
        ServerRegistration server = servers.get(serverId);
        return server == null ? serverId : server.name();
    }

    private void connectToServer(String serverId) {
        ServerRegistration server = servers.get(serverId);
        if (server == null) return;

        servers.put(serverId, server.withStatus(ServerStatus.CONNECTING));
        log.info("Connecting to MCP server: {} at {}", server.name(), server.url());

        // Initialize connection and then discover tools (using defer to ensure ordering)
        // Retry once after 2s if 0 tools are found (handles initialization race with compliant MCP servers)
        long listing = startListing(serverId);
        initializeConnection(serverId)
            .then(Mono.defer(() -> discoverTools(serverId)))
            .flatMap(tools -> {
                if (tools.isEmpty()) {
                    log.info("Got 0 tools from {}, retrying after delay", server.name());
                    return Mono.delay(java.time.Duration.ofSeconds(2))
                        .then(Mono.defer(() -> discoverTools(serverId)));
                }
                return Mono.just(tools);
            })
            .timeout(CONNECT_DEADLINE)
            .filter(tools -> isLatestListing(serverId, listing))
            .subscribe(
                tools -> onConnected(serverId, server, tools),
                error -> {
                    log.error("Failed to connect to MCP server {}: {}", server.name(), LogContent.reason(error));
                    setFailed(serverId, failureText(error));
                    recordFeedback(FeedbackEntry.failure(server.name(), serverId, "connect", error.getMessage()));
                }
            );
    }

    /**
     * Store the tools a connect discovered. A reconnect that finds no tools (a replacement
     * server still starting) keeps the tools already known and marks the server ERROR, so
     * the next re-registration connects again instead of agents losing the tools meanwhile.
     */
    private void onConnected(String serverId, ServerRegistration server, List<ToolInfo> tools) {
        if (tools.isEmpty() && !getToolsForServer(serverId).isEmpty()) {
            reportNoTools(serverId, server, "Reconnected to " + server.name() + " but it listed no tools, keeping the "
                + getToolsForServer(serverId).size() + " known");
            setFailed(serverId, "the server listed no tools");
            return;
        }
        serverTools.put(serverId, tools);
        ToolOverrides.warnUnmatched(tools, serverOverrides.get(serverId), server.name());
        toolsListedAt.put(serverId, Instant.now());
        setStatus(serverId, ServerStatus.CONNECTED);
        toolsChanged();
        if (tools.isEmpty()) {
            reportNoTools(serverId, server, "Connected to MCP server " + server.name()
                + " but it lists no tools; check its credentials and URL");
            return;
        }
        log.info("Connected to MCP server {} with {} tools", server.name(), tools.size());
        recordFeedback(FeedbackEntry.success(server.name(), serverId, "connect"));
        recordFeedback(FeedbackEntry.success(server.name(), serverId, OP_DISCOVER, tools.size()));
    }

    /** One report for a server that listed no tools: a warning and a failed-discovery feedback entry. */
    private void reportNoTools(String serverId, ServerRegistration server, String what) {
        log.warn("{}; the gateway connects again with the next registration", what);
        recordFeedback(FeedbackEntry.failure(server.name(), serverId, OP_DISCOVER, "the server lists no tools"));
    }

    /**
     * Get and clear feedback entries for a server (consumed by operator).
     */
    public List<FeedbackEntry> consumeFeedback(String serverId) {
        List<FeedbackEntry> entries = feedbackLog.remove(serverId);
        return entries != null ? entries : Collections.emptyList();
    }

    /**
     * Get all feedback entries across all servers (consumed by operator).
     */
    public Map<String, List<FeedbackEntry>> consumeAllFeedback() {
        Map<String, List<FeedbackEntry>> all = new ConcurrentHashMap<>(feedbackLog);
        feedbackLog.clear();
        return all;
    }

    private void recordFeedback(FeedbackEntry entry) {
        feedbackLog.computeIfAbsent(entry.serverId(), k -> Collections.synchronizedList(new ArrayList<>()))
            .add(entry);
    }
}
