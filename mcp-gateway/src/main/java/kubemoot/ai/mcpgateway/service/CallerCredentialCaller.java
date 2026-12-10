package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import kubemoot.ai.mcpgateway.model.CallerCredentialConfig;
import kubemoot.ai.mcpgateway.model.CallerIdentity;
import kubemoot.ai.mcpgateway.model.CallerToken;
import kubemoot.ai.mcpgateway.model.McpMessage;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.http.HttpHeaders;
import org.springframework.http.MediaType;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.core.publisher.Mono;

import java.io.IOException;
import java.net.URI;
import java.time.Duration;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Set;
import java.util.regex.Pattern;

/**
 * Makes a {@code tools/call} to a server in caller-credential mode {@code Required} with the
 * token of the person who asked. The token is leased for this call (see
 * {@link CredentialLeaseClient}), sent on one upstream call and dropped; the server's own
 * registered credential is never sent here, and a call with no lease makes no upstream request.
 *
 * <p>Each call opens its own upstream session (initialize, the call, then a best-effort close),
 * so no session is tied to one person's token. The server's own endpoint is tried first; a 403
 * moves to each fallback endpoint in order with the same token (a 401 also moves on, because one
 * service can have a sign-in issuer per endpoint). When every endpoint refuses, the
 * first refusal's text is the tool result. Every failure is a tool result the agent can report;
 * none is thrown.</p>
 */
public class CallerCredentialCaller {

    private static final String MESSAGE_FIELD = "message";

    private static final Logger log = LoggerFactory.getLogger(CallerCredentialCaller.class);
    private static final String SESSION_HEADER = "Mcp-Session-Id";
    private static final String REDACTED = "<redacted>";
    private static final int MAX_REFUSAL_CHARS = 300;
    private static final Pattern NO_SUCH_TOOL = Pattern.compile(
        "not an existing tool|unknown tool|no such tool|tool not found|tool .{0,80} not found",
        Pattern.CASE_INSENSITIVE);
    private static final int HTTP_UNAUTHORIZED = 401;
    private static final int HTTP_FORBIDDEN = 403;
    private static final Map<String, Object> INIT_PARAMS = Map.of(
        "protocolVersion", "2024-11-05",
        "capabilities", Map.of(),
        "clientInfo", Map.of("name", "kubemoot-mcp-gateway", "version", "0.1.0"));

    /** One reply from an upstream endpoint. */
    private record Reply(int status, String session, String body) { }

    /** What one endpoint did with the call. */
    private sealed interface Outcome permits Replied, Refused, Rejected, Failed { }

    private record Replied(McpMessage message) implements Outcome { }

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

    private final CredentialLeaseClient leases;
    private final ObjectMapper objectMapper;
    private final WebClient client;
    private final Duration callTimeout;

    public CallerCredentialCaller(McpGatewayProperties properties, WebClient.Builder builder,
                                  ObjectMapper objectMapper) {
        this.leases = new CredentialLeaseClient(properties, builder, objectMapper);
        this.objectMapper = objectMapper;
        // No default headers: nothing the server was registered with can ride along.
        this.client = builder.clone().build();
        this.callTimeout = properties.getCredentialBroker().getCallTimeout();
    }

    /**
     * @param primaryUrl the server's own endpoint, exactly as registered
     * @return the tool result; never an error signal
     */
    public Mono<McpMessage> call(String primaryUrl, CallerCredentialConfig config, McpMessage request,
                                 CallerIdentity who) {
        if (who == null) {
            log.warn("Tool call to a per-person server carried no conversation and principal");
            return Mono.just(toolError(request, noGrant(config)));
        }
        McpMessage outgoing = config.relayContext() ? withContext(request, who) : request;
        return leases.lease(config, who).flatMap(lease -> switch (lease) {
            case CredentialLeaseClient.Granted granted ->
                tryEndpoints(endpoints(primaryUrl, config), 0, granted, outgoing, config, null);
            case CredentialLeaseClient.Denied denied -> Mono.just(toolError(request, denial(denied, config)));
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
        McpMessage request = McpMessage.request(1, "tools/list", Map.of());
        return attempt(urls.get(index), granted, request, config)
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
            return toolNames(replied.message()).<Listing>map(Listed::new).orElseGet(ListFailed::new);
        }
        return new ListFailed();
    }

    /** The tool names in a {@code tools/list} reply; empty when the reply is an error or holds no list. */
    private static Optional<Set<String>> toolNames(McpMessage message) {
        if (message.error() != null || !(message.result() instanceof Map<?, ?> result)
            || !(result.get("tools") instanceof List<?> tools)) {
            return Optional.empty();
        }
        Set<String> names = new LinkedHashSet<>();
        for (Object tool : tools) {
            if (tool instanceof Map<?, ?> entry && entry.get("name") instanceof String name && !name.isBlank()) {
                names.add(name);
            }
        }
        return Optional.of(names);
    }

    private static List<String> endpoints(String primaryUrl, CallerCredentialConfig config) {
        var all = new ArrayList<String>();
        all.add(primaryUrl);
        all.addAll(config.onForbidden());
        return all;
    }

    private Mono<McpMessage> tryEndpoints(List<String> urls, int index, CredentialLeaseClient.Granted granted,
                                          McpMessage request, CallerCredentialConfig config, Earlier first) {
        return attempt(urls.get(index), granted, request, config)
            .flatMap(outcome -> {
                Earlier earlier = first == null ? earlierOf(outcome, config) : first;
                if (index + 1 < urls.size() && movesOn(outcome, index, earlier)) {
                    return tryEndpoints(urls, index + 1, granted, request, config, earlier);
                }
                return Mono.just(finish(outcome, index, request, config, earlier));
            });
    }

    /** One call at one endpoint; a failure to reach it is an outcome, never an error signal. */
    private Mono<Outcome> attempt(String url, CredentialLeaseClient.Granted granted, McpMessage request,
                                  CallerCredentialConfig config) {
        return callOne(url, granted, request, config)
            .onErrorResume(e -> {
                log.warn("Call with a person's token failed: {}", e.getClass().getSimpleName());
                return Mono.just(new Failed("The server could not be reached. Ask again."));
            });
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
        return outcome instanceof Replied replied && isUnknownTool(replied.message());
    }

    /**
     * How a server answers a tool it lacks: JSON-RPC method not found or invalid params, or an error
     * (as a JSON-RPC error or as an error result) whose text says the tool does not exist.
     */
    private static boolean isUnknownTool(McpMessage message) {
        McpMessage.McpError error = message.error();
        if (error != null) {
            return error.code() == -32601 || error.code() == -32602 || saysNoSuchTool(error.message());
        }
        if (message.result() instanceof Map<?, ?> result && Boolean.TRUE.equals(result.get("isError"))
            && result.get("content") instanceof List<?> content) {
            return content.stream().anyMatch(part -> part instanceof Map<?, ?> m
                && saysNoSuchTool(String.valueOf(m.get("text"))));
        }
        return false;
    }

    private static boolean saysNoSuchTool(String text) {
        return text != null && NO_SUCH_TOOL.matcher(text).find();
    }

    /** The answer once no endpoint is left to try. */
    private static McpMessage finish(Outcome outcome, int index, McpMessage request,
                                     CallerCredentialConfig config, Earlier earlier) {
        return switch (outcome) {
            case Replied replied when !unknownToolOnFallback(outcome, index, earlier) -> replied.message();
            case Rejected rejected -> toolError(request, rejected(config, rejected));
            case Failed failed when earlier == null -> toolError(request, failed.text());
            default -> earlier.signIn() ? toolError(request, noSuchToolForSignIn(outcome, request, config, earlier))
                : refusalResult(request, earlier.text());
        };
    }

    /**
     * The primary endpoint rejected the sign-in and the fallback does not have the tool: the person's
     * sign-in does not include the tool, which the fallback's "not an existing tool" would hide.
     */
    private static String noSuchToolForSignIn(Outcome outcome, McpMessage request,
                                              CallerCredentialConfig config, Earlier earlier) {
        if (!(outcome instanceof Replied)) {
            return earlier.text();
        }
        return yourAccount(config) + " sign-in does not include " + toolName(request)
            + " (HTTP " + earlier.status() + " at " + earlier.where() + ").";
    }

    private static String toolName(McpMessage request) {
        Object name = request.params() == null ? null : request.params().get("name");
        return name == null ? "this tool" : "the tool " + name;
    }

    /**
     * One call at one endpoint. A connected account's token (the server takes an account, not a
     * verifier) is sent only to an https address on a host the account declares; with no declared
     * hosts, or at any other endpoint, nothing is called and nothing is sent.
     */
    private Mono<Outcome> callOne(String url, CredentialLeaseClient.Granted granted, McpMessage call,
                                  CallerCredentialConfig config) {
        boolean account = config.verifier() == null;
        if (account && !TokenHosts.permit(url, granted.tokenHosts())) {
            log.warn("A connected account's token was not sent: the server's address is not on its token hosts");
            return Mono.just(new Failed("This server is not on a host your " + config.account()
                + " account may be used at, so it was not called."));
        }
        return Mono.defer(() -> callAt(URI.create(url), granted.token(), call));
    }

    private Mono<Outcome> callAt(URI endpoint, CallerToken token, McpMessage call) {
        return exchange(endpoint, token, null, McpMessage.request(1, "initialize", INIT_PARAMS))
            .flatMap(init -> {
                Outcome early = byStatus(init, endpoint, token);
                if (early != null) {
                    return Mono.just(early);
                }
                String session = init.session();
                return exchange(endpoint, token, session, McpMessage.notification("notifications/initialized"))
                    .then(Mono.defer(() -> exchange(endpoint, token, session, call)))
                    .map(reply -> toOutcome(reply, endpoint, token))
                    .flatMap(outcome -> closeSession(endpoint, token, session).thenReturn(outcome));
            })
            .timeout(callTimeout);
    }

    private Outcome byStatus(Reply reply, URI endpoint, CallerToken token) {
        if (reply.status() == HTTP_UNAUTHORIZED) {
            return new Rejected(reply.status(), endpoint.getHost() + endpoint.getPath());
        }
        if (reply.status() == HTTP_FORBIDDEN) {
            return new Refused(refusalText(reply.body(), token));
        }
        if (reply.status() < 200 || reply.status() >= 300) {
            return new Failed("The server answered with an error (HTTP " + reply.status() + "). Ask again.");
        }
        return null;
    }

    private Outcome toOutcome(Reply reply, URI endpoint, CallerToken token) {
        Outcome early = byStatus(reply, endpoint, token);
        if (early != null) {
            return early;
        }
        McpMessage message = parse(reply.body());
        return message == null ? new Failed("The server's reply could not be read. Ask again.")
            : new Replied(message);
    }

    private Mono<Void> closeSession(URI endpoint, CallerToken token, String session) {
        if (session == null) {
            return Mono.empty();
        }
        return client.delete().uri(endpoint)
            .header(HttpHeaders.AUTHORIZATION, "Bearer " + token.value())
            .header(SESSION_HEADER, session)
            .exchangeToMono(response -> response.releaseBody())
            .timeout(Duration.ofSeconds(5))
            .onErrorResume(e -> Mono.empty());
    }

    private Mono<Reply> exchange(URI endpoint, CallerToken token, String session, Object body) {
        var spec = client.post().uri(endpoint)
            .header(HttpHeaders.AUTHORIZATION, "Bearer " + token.value())
            .header(HttpHeaders.ACCEPT, "application/json, text/event-stream")
            .contentType(MediaType.APPLICATION_JSON);
        if (session != null) {
            spec = spec.header(SESSION_HEADER, session);
        }
        return spec.bodyValue(body)
            .exchangeToMono(response -> CredentialLeaseClient.bodyText(response)
                .map(text -> new Reply(response.statusCode().value(),
                    response.headers().asHttpHeaders().getFirst(SESSION_HEADER), text)));
    }

    /** The JSON-RPC message in a reply, plain or as a server-sent event; null when none can be read. */
    private McpMessage parse(String body) {
        String text = body == null ? "" : body.trim();
        try {
            if (text.startsWith("{")) {
                return objectMapper.readValue(text, McpMessage.class);
            }
            for (String line : text.split("\\R")) {
                if (line.startsWith("data:") && line.substring(5).trim().startsWith("{")) {
                    return objectMapper.readValue(line.substring(5).trim(), McpMessage.class);
                }
            }
        } catch (IOException e) {
            log.warn("A reply from a per-person server could not be parsed");
        }
        return null;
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

    /** The request with the person's two ids in its {@code _meta}; ids only, never a token. */
    static McpMessage withContext(McpMessage request, CallerIdentity who) {
        var params = new LinkedHashMap<String, Object>(request.params() == null ? Map.of() : request.params());
        var meta = new LinkedHashMap<String, Object>();
        if (params.get("_meta") instanceof Map<?, ?> existing) {
            existing.forEach((k, v) -> meta.put(String.valueOf(k), v));
        }
        meta.put(CallerIdentity.CONVERSATION_KEY, who.conversationId());
        meta.put(CallerIdentity.PRINCIPAL_KEY, who.principalId());
        params.put("_meta", meta);
        return request.withParams(params);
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

    private static McpMessage refusalResult(McpMessage request, String upstreamText) {
        return toolError(request, upstreamText + " The asking person's account does not include this tool.");
    }

    private static McpMessage toolError(McpMessage request, String text) {
        return McpMessage.response(request.id(), Map.of(
            "isError", true,
            "content", List.of(Map.of("type", "text", "text", text))));
    }
}
