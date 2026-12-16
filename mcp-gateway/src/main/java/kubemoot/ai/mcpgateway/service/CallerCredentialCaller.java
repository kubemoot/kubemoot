package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.modelcontextprotocol.client.McpAsyncClient;
import io.modelcontextprotocol.client.McpClient;
import io.modelcontextprotocol.json.McpJsonDefaults;
import io.modelcontextprotocol.json.McpJsonMapper;
import io.modelcontextprotocol.spec.McpError;
import io.modelcontextprotocol.spec.McpSchema;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import kubemoot.ai.mcpgateway.config.McpWire;
import kubemoot.ai.mcpgateway.model.CallerCredentialConfig;
import kubemoot.ai.mcpgateway.model.CallerIdentity;
import kubemoot.ai.mcpgateway.model.CallerToken;
import kubemoot.ai.mcpgateway.model.ToolCall;
import kubemoot.ai.mcpgateway.model.ToolReply;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.ai.mcp.client.webflux.transport.WebClientStreamableHttpTransport;
import org.springframework.http.HttpHeaders;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.core.publisher.Mono;

import java.io.IOException;
import java.net.URI;
import java.time.Duration;
import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Set;
import java.util.regex.Pattern;

/**
 * Makes a tool call to a server in caller-credential mode {@code Required} with the
 * token of the person who asked. The token is leased for this call (see
 * {@link CredentialLeaseClient}), sent on one upstream call and dropped; the server's own
 * registered credential is never sent here, and a call with no lease makes no upstream request.
 *
 * <p>Each call opens its own upstream session through the MCP SDK (the handshake, the call, then a
 * best-effort close), so no session is tied to one person's token. The server's own endpoint is
 * tried first; a 403 moves to each fallback endpoint in order with the same token (a 401 also
 * moves on, because one service can have a sign-in issuer per endpoint). When every endpoint
 * refuses, the first refusal's text is the tool result. Every failure is a tool result the agent
 * can report; none is thrown.</p>
 */
public class CallerCredentialCaller {

    private static final String MESSAGE_FIELD = "message";

    private static final Logger log = LoggerFactory.getLogger(CallerCredentialCaller.class);
    private static final String REDACTED = "<redacted>";
    private static final int MAX_REFUSAL_CHARS = 300;
    private static final Pattern NO_SUCH_TOOL = Pattern.compile(
        "not an existing tool|unknown tool|no such tool|tool not found|tool .{0,80} not found",
        Pattern.CASE_INSENSITIVE);
    private static final int HTTP_UNAUTHORIZED = 401;
    private static final int HTTP_FORBIDDEN = 403;
    private static final int JSON_RPC_METHOD_NOT_FOUND = -32601;
    private static final int JSON_RPC_INVALID_PARAMS = -32602;

    /** What one endpoint answered the operation with: a reply (for a call) or the tool names (for a listing). */
    private record Answer(ToolReply reply, Set<String> names) { }

    /** What one endpoint did with the call. */
    private sealed interface Outcome permits Replied, Refused, Rejected, Failed { }

    private record Replied(Answer answer) implements Outcome { }

    private record Refused(String text) implements Outcome { }

    private record Rejected(int status, String where) implements Outcome { }

    private record Failed(String text) implements Outcome { }

    /** What listing a server's tools with one person's token came to. */
    sealed interface Listing permits Listed, NoAccess, ListFailed { }

    /** The names of the tools the server offers this person. */
    record Listed(Set<String> names) implements Listing { }

    /** Every endpoint refused the person's token: the person has none of this server's tools. */
    record NoAccess() implements Listing { }

    /** No endpoint could say, for a reason other than a refusal (an error, a timeout, a reply that did not parse). */
    record ListFailed() implements Listing { }

    /** What the first endpoint answered when a later one is tried: a refusal text, or a rejected sign-in. */
    private record Earlier(String text, boolean signIn, int status, String where) { }

    /** One operation on an open session: the call, or the listing. */
    private interface Operation {
        Mono<Answer> run(McpAsyncClient client);
    }

    private final CredentialLeaseClient leases;
    private final ObjectMapper objectMapper;
    private final WebClient.Builder builder;
    private final McpJsonMapper jsonMapper = McpJsonDefaults.getMapper();
    private final Duration callTimeout;
    private final int maxResponseBytes;

    public CallerCredentialCaller(McpGatewayProperties properties, WebClient.Builder builder,
                                  ObjectMapper objectMapper) {
        this.leases = new CredentialLeaseClient(properties, builder, objectMapper);
        this.objectMapper = objectMapper;
        // No default headers: nothing the server was registered with can ride along.
        this.builder = builder.clone();
        this.callTimeout = properties.getCredentialBroker().getCallTimeout();
        this.maxResponseBytes = properties.maxResponseBytes();
    }

    /**
     * @param primaryUrl the server's own endpoint, exactly as registered
     * @return the tool result; never an error signal
     */
    public Mono<ToolReply> call(String primaryUrl, CallerCredentialConfig config, ToolCall request,
                                CallerIdentity who) {
        if (who == null) {
            log.warn("Tool call to a per-person server carried no conversation and principal");
            return Mono.just(ToolReply.toolError(noGrant(config)));
        }
        ToolCall outgoing = config.relayContext() ? request.withContext(who) : request;
        return leases.lease(config, who).flatMap(lease -> switch (lease) {
            case CredentialLeaseClient.Granted granted ->
                tryEndpoints(endpoints(primaryUrl, config), 0, granted, outgoing, config, null);
            case CredentialLeaseClient.Denied denied -> Mono.just(ToolReply.toolError(denial(denied, config)));
        });
    }

    /**
     * A call made with the calling crew's own projected token and no person's: the token is sent on one session of
     * its own and dropped. The server (a Moot's door, for a call between crews) verifies it, so the gateway never
     * judges it. Every failure is a tool result the agent can report; none is thrown.
     */
    public Mono<ToolReply> callWithCrewToken(String url, CallerToken token, ToolCall request) {
        Operation call = client -> client.callTool(
                new McpSchema.CallToolRequest(request.name(), request.arguments(), request.metaOrNull()))
            .map(result -> new Answer(ToolReply.of(result), null));
        return Mono.defer(() -> runAt(URI.create(url), token, call)).map(outcome -> switch (outcome) {
            case Replied replied -> replied.answer().reply();
            case Refused refused -> ToolReply.toolError(refused.text());
            case Rejected rejected -> ToolReply.toolError("The server did not accept this crew's token (HTTP "
                + rejected.status() + " at " + rejected.where() + ").");
            case Failed failed -> ToolReply.toolError(failed.text());
        });
    }

    /** The lease client this caller uses, so a listing for a person asks the broker the same way a call does. */
    CredentialLeaseClient leases() {
        return leases;
    }

    /**
     * Asks the server's own endpoint which tools it offers the person whose token {@code granted}
     * is, and on a 401 or 403 asks each fallback endpoint in turn, as a call would. The answer
     * is the first endpoint's list that is given. When every endpoint refuses the token, the
     * person has none of the server's tools: never the list the server gives anyone else. An
     * endpoint that fails some other way ends the question with {@link ListFailed}, so a fallback's
     * shorter list is not taken for the person's.
     */
    Mono<Listing> listTools(String primaryUrl, CallerCredentialConfig config, CredentialLeaseClient.Granted granted) {
        return listAt(endpoints(primaryUrl, config), 0, granted, config);
    }

    private Mono<Listing> listAt(List<String> urls, int index, CredentialLeaseClient.Granted granted,
                                 CallerCredentialConfig config) {
        Operation list = client -> client.listTools()
            .map(listed -> new Answer(null, namesOf(listed.tools())));
        return attempt(urls.get(index), granted, list, config)
            .flatMap(outcome -> {
                boolean refused = isRefusal(outcome);
                if (refused && index + 1 < urls.size()) {
                    return listAt(urls, index + 1, granted, config);
                }
                return Mono.just(listingOf(outcome, refused));
            });
    }

    private static Listing listingOf(Outcome outcome, boolean refused) {
        if (refused) {
            return new NoAccess();
        }
        if (outcome instanceof Replied replied) {
            return Optional.ofNullable(replied.answer().names()).<Listing>map(Listed::new).orElseGet(ListFailed::new);
        }
        return new ListFailed();
    }

    /** The names of the listed tools, blank names left out. */
    private static Set<String> namesOf(List<McpSchema.Tool> tools) {
        Set<String> names = new LinkedHashSet<>();
        for (McpSchema.Tool tool : tools) {
            if (tool.name() != null && !tool.name().isBlank()) {
                names.add(tool.name());
            }
        }
        return names;
    }

    private static List<String> endpoints(String primaryUrl, CallerCredentialConfig config) {
        var all = new ArrayList<String>();
        all.add(primaryUrl);
        all.addAll(config.onForbidden());
        return all;
    }

    private Mono<ToolReply> tryEndpoints(List<String> urls, int index, CredentialLeaseClient.Granted granted,
                                         ToolCall request, CallerCredentialConfig config, Earlier first) {
        Operation call = client -> client.callTool(
                new McpSchema.CallToolRequest(request.name(), request.arguments(), request.metaOrNull()))
            .map(result -> new Answer(ToolReply.of(result), null));
        return attempt(urls.get(index), granted, call, config)
            .flatMap(outcome -> {
                Earlier earlier = first == null ? earlierOf(outcome, config) : first;
                if (index + 1 < urls.size() && movesOn(outcome, index, earlier)) {
                    return tryEndpoints(urls, index + 1, granted, request, config, earlier);
                }
                return Mono.just(finish(outcome, index, request, config, earlier));
            });
    }

    /** One operation at one endpoint; a failure to reach it is an outcome, never an error signal. */
    private Mono<Outcome> attempt(String url, CredentialLeaseClient.Granted granted, Operation operation,
                                  CallerCredentialConfig config) {
        boolean account = config.verifier() == null;
        if (account && !TokenHosts.permit(url, granted.tokenHosts())) {
            log.warn("A connected account's token was not sent: the server's address is not on its token hosts");
            return Mono.just(new Failed("This server is not on a host your " + config.account()
                + " account may be used at, so it was not called."));
        }
        return Mono.defer(() -> runAt(URI.create(url), granted.token(), operation));
    }

    /** The endpoint refused the person's token (403), or rejected it (401): the next endpoint may accept it. */
    private static boolean isRefusal(Outcome outcome) {
        return outcome instanceof Refused || outcome instanceof Rejected;
    }

    /** The first endpoint's refusal or rejection, kept in case a later endpoint cannot answer either. */
    private static Earlier earlierOf(Outcome outcome, CallerCredentialConfig config) {
        return switch (outcome) {
            case Refused refused -> new Earlier(refused.text(), false, HTTP_FORBIDDEN, "");
            case Rejected rejected -> new Earlier(rejected(config, rejected), true, rejected.status(), rejected.where());
            default -> null;
        };
    }

    /**
     * A refusal or a rejected sign-in moves to the next endpoint, and so does a fallback that does not
     * know the tool. A service with one issuer per endpoint answers 401 to a token another of its
     * issuers signed, so a 401 at the primary does not yet say the person's sign-in is bad.
     */
    private static boolean movesOn(Outcome outcome, int index, Earlier earlier) {
        return isRefusal(outcome) || unknownToolOnFallback(outcome, index, earlier);
    }

    private static boolean unknownToolOnFallback(Outcome outcome, int index, Earlier earlier) {
        if (index == 0 || earlier == null) {
            return false;
        }
        return outcome instanceof Replied replied && replied.answer().reply() != null
            && isUnknownTool(replied.answer().reply());
    }

    /**
     * How a server answers a tool it lacks: MCP method not found or invalid params, or an error
     * (as an MCP error or as an error result) whose text says the tool does not exist.
     */
    private static boolean isUnknownTool(ToolReply reply) {
        if (reply.isFailure()) {
            int code = reply.error().code();
            return code == JSON_RPC_METHOD_NOT_FOUND || code == JSON_RPC_INVALID_PARAMS
                || saysNoSuchTool(reply.error().message());
        }
        McpSchema.CallToolResult result = reply.result();
        if (Boolean.TRUE.equals(result.isError())) {
            return result.content().stream().anyMatch(part -> part instanceof McpSchema.TextContent text
                && saysNoSuchTool(text.text()));
        }
        return false;
    }

    private static boolean saysNoSuchTool(String text) {
        return text != null && NO_SUCH_TOOL.matcher(text).find();
    }

    /** The answer once no endpoint is left to try. */
    private static ToolReply finish(Outcome outcome, int index, ToolCall request,
                                    CallerCredentialConfig config, Earlier earlier) {
        return switch (outcome) {
            case Replied replied when !unknownToolOnFallback(outcome, index, earlier) -> replied.answer().reply();
            case Rejected rejected -> ToolReply.toolError(rejected(config, rejected));
            case Failed failed when earlier == null -> ToolReply.toolError(failed.text());
            default -> earlier.signIn() ? ToolReply.toolError(noSuchToolForSignIn(outcome, request, config, earlier))
                : refusalResult(earlier.text());
        };
    }

    /**
     * The primary endpoint rejected the sign-in and the fallback does not have the tool: the person's
     * sign-in does not include the tool, which the fallback's "not an existing tool" would hide.
     */
    private static String noSuchToolForSignIn(Outcome outcome, ToolCall request,
                                              CallerCredentialConfig config, Earlier earlier) {
        if (!(outcome instanceof Replied)) {
            return earlier.text();
        }
        return yourAccount(config) + " sign-in does not include the tool " + request.name()
            + " (HTTP " + earlier.status() + " at " + earlier.where() + ").";
    }

    /**
     * One operation at one endpoint, on a session of its own that carries the person's token and is
     * closed afterwards. The status of a refusal is read from what the HTTP layer saw, because the
     * SDK's transport hides it when the refusal's body is JSON.
     */
    private Mono<Outcome> runAt(URI endpoint, CallerToken token, Operation operation) {
        HttpOutcome http = new HttpOutcome();
        return Mono.usingWhen(
                Mono.fromSupplier(() -> open(endpoint, token)),
                client -> http.guard(client.initialize().then(Mono.defer(() -> operation.run(client)))),
                client -> client.closeGracefully().timeout(Duration.ofSeconds(5)).onErrorComplete())
            .<Outcome>map(Replied::new)
            .timeout(callTimeout)
            .contextWrite(context -> context.put(HttpOutcome.KEY, http))
            .onErrorResume(e -> Mono.just(failureOutcome(e, http, endpoint, token)));
    }

    private McpAsyncClient open(URI endpoint, CallerToken token) {
        String base = endpoint.getScheme() + "://" + endpoint.getRawAuthority();
        String path = endpoint.getRawPath() == null || endpoint.getRawPath().isEmpty() ? "/" : endpoint.getRawPath();
        String endpointPath = endpoint.getRawQuery() == null ? path : path + "?" + endpoint.getRawQuery();
        WebClient.Builder perCall = builder.clone().baseUrl(base).filter(HttpOutcome.recorder(maxResponseBytes))
            .defaultHeader(HttpHeaders.AUTHORIZATION, "Bearer " + token.value());
        var transport = WebClientStreamableHttpTransport.builder(perCall).jsonMapper(jsonMapper)
            .endpoint(endpointPath).build();
        return McpClient.async(transport)
            .clientInfo(new McpSchema.Implementation(McpWire.GATEWAY_NAME, McpWire.version()))
            .requestTimeout(callTimeout)
            .initializationTimeout(callTimeout)
            .build();
    }

    /** What a failed operation means: a refusal, a rejected sign-in, an MCP error the server answered, or a failure to get an answer. */
    private Outcome failureOutcome(Throwable e, HttpOutcome http, URI endpoint, CallerToken token) {
        if (http.status() == HTTP_UNAUTHORIZED) {
            return new Rejected(http.status(), endpoint.getHost() + endpoint.getPath());
        }
        if (http.status() == HTTP_FORBIDDEN) {
            return new Refused(refusalText(http.body(), token));
        }
        if (e instanceof McpError answered) {
            return new Replied(new Answer(ToolReply.failed(answered.getJsonRpcError().code(),
                answered.getJsonRpcError().message()), null));
        }
        log.warn("Call with a person's token failed: {}", e.getClass().getSimpleName());
        if (http.status() != 0) {
            return new Failed("The server answered with an error (HTTP " + http.status() + "). Ask again.");
        }
        return new Failed("The server could not be reached. Ask again.");
    }

    /** The upstream's own reason for a refusal, bounded, with the token scrubbed from it. */
    private String refusalText(String body, CallerToken token) {
        String reason = reasonIn(body == null ? "" : body.trim());
        reason = reason.replace(token.value(), REDACTED).replaceAll("\\p{Cntrl}+", " ").trim();
        if (reason.length() > MAX_REFUSAL_CHARS) {
            reason = reason.substring(0, MAX_REFUSAL_CHARS);
        }
        return reason.isEmpty() ? "The server refused this call (HTTP 403)." : reason;
    }

    private String reasonIn(String body) {
        if (!body.startsWith("{")) {
            return body;
        }
        try {
            JsonNode node = objectMapper.readTree(body);
            for (String field : List.of(MESSAGE_FIELD, "error_description", "detail", "error")) {
                JsonNode value = node.path(field);
                if (value.isTextual() && !value.asText().isBlank()) {
                    return value.asText();
                }
                if (value.path(MESSAGE_FIELD).isTextual()) {
                    return value.path(MESSAGE_FIELD).asText();
                }
            }
        } catch (IOException e) {
            return "";
        }
        return body;
    }

    private static String noGrant(CallerCredentialConfig config) {
        return "This tool uses the asking person's own " + config.account()
            + " account and none is connected for this question. Connect your " + config.account()
            + " account and ask again.";
    }

    private static String yourAccount(CallerCredentialConfig config) {
        return "Your " + config.account();
    }

    private static String denial(CredentialLeaseClient.Denied denied, CallerCredentialConfig config) {
        return switch (denied.reason()) {
            case NO_GRANT -> noGrant(config);
            case NEEDS_RECONNECT -> yourAccount(config) + " connection no longer works. Connect your "
                + config.account() + " account again and ask again.";
            case EXPIRED -> yourAccount(config) + " sign-in expired. Sign in again and ask again.";
            case UNAVAILABLE -> "Sign-in is unavailable right now: the credential service could not be reached."
                + " Ask again.";
        };
    }

    private static String rejected(CallerCredentialConfig config, Rejected at) {
        return config.account() + " rejected your sign-in (HTTP " + at.status() + " at " + at.where()
            + "). Connect your " + config.account()
            + " account again and ask again.";
    }

    private static ToolReply refusalResult(String upstreamText) {
        return ToolReply.toolError(upstreamText + " The asking person's account does not include this tool.");
    }
}
