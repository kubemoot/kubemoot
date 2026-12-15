package kubemoot.ai.mcpgateway.service;

import ch.qos.logback.classic.Level;
import ch.qos.logback.classic.Logger;
import ch.qos.logback.classic.spi.ILoggingEvent;
import ch.qos.logback.core.read.ListAppender;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import kubemoot.ai.mcpgateway.model.CallerCredentialConfig;
import kubemoot.ai.mcpgateway.model.CallerCredentialConfig.Mode;
import kubemoot.ai.mcpgateway.model.CallerIdentity;
import kubemoot.ai.mcpgateway.model.ToolRequirement;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import org.slf4j.LoggerFactory;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.core.publisher.Mono;

import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Clock;
import java.time.Duration;
import java.time.Instant;
import java.time.ZoneOffset;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.Executors;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.function.BooleanSupplier;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * The tools of a server whose calls carry the person's credential are the ones the server offers
 * that person's own token. The lease broker and the upstream servers are fakes: the expert
 * upstream answers {@code tools/list} by bearer token, the search endpoint is the fallback.
 */
class PersonToolListsTest {

    private static final String SA_TOKEN = "sa-token-projected-42";
    private static final String ALICE_TOKEN = "ALICE-SECRET-TOKEN-1";
    private static final String BOB_TOKEN = "BOB-SECRET-TOKEN-2";
    private static final Set<String> EXPERT_TOOLS = Set.of("search", "ask_experts", "cite");
    private static final Set<String> SEARCH_TOOLS = Set.of("search");

    /** A mutable clock the tests move. */
    private static final class TestClock extends Clock {
        private volatile Instant now = Instant.parse("2030-01-01T00:00:00Z");

        void advance(Duration by) {
            now = now.plus(by);
        }

        @Override public java.time.ZoneId getZone() {
            return ZoneOffset.UTC;
        }

        @Override public Clock withZone(java.time.ZoneId zone) {
            return this;
        }

        @Override public Instant instant() {
            return now;
        }
    }

    private final ObjectMapper mapper = new ObjectMapper().findAndRegisterModules();
    private final TestClock clock = new TestClock();
    private final AtomicInteger expertLists = new AtomicInteger();
    private final AtomicInteger searchLists = new AtomicInteger();
    /** Initialize requests the expert upstream refused with a non-200 status. */
    private final AtomicInteger refusals = new AtomicInteger();
    private final List<String> leasedConversations = new CopyOnWriteArrayList<>();
    /** Bearer token to the status the expert upstream answers it with on tools/list (200 when absent). */
    private final Map<String, Integer> expertStatus = new ConcurrentHashMap<>();
    /** Conversation to the broker's status and token. */
    private final Map<String, Integer> leaseStatus = new ConcurrentHashMap<>();
    private final Map<String, String> leaseToken = new ConcurrentHashMap<>();
    private final Map<String, Instant> leaseEnds = new ConcurrentHashMap<>();
    private final Map<String, List<String>> leaseScopes = new ConcurrentHashMap<>();
    private final ListAppender<ILoggingEvent> logs = new ListAppender<>();
    private final Logger root = (Logger) LoggerFactory.getLogger(Logger.ROOT_LOGGER_NAME);
    private Level rootLevel;
    private HttpServer expertServer;
    private HttpServer searchServer;
    private HttpServer broker;
    private McpGatewayProperties properties;

    @BeforeEach
    void start(@TempDir Path dir) throws IOException {
        Path tokenFile = dir.resolve("token");
        Files.writeString(tokenFile, SA_TOKEN + "\n");
        properties = new McpGatewayProperties();
        properties.getCredentialBroker().setTokenFile(tokenFile.toString());
        properties.getPersonTools().setTtl(Duration.ofMinutes(4));
        expertServer = upstream(true);
        searchServer = upstream(false);
        broker = broker();
        properties.getCredentialBroker().setUrl(base(broker));
        rootLevel = root.getLevel();
        root.setLevel(Level.TRACE);
        logs.start();
        root.addAppender(logs);
        grant("conv-alice", ALICE_TOKEN);
        grant("conv-bob", BOB_TOKEN);
        expertStatus.put("Bearer " + BOB_TOKEN, 403);
    }

    @AfterEach
    void stop() {
        root.detachAppender(logs);
        root.setLevel(rootLevel);
        expertServer.stop(0);
        searchServer.stop(0);
        broker.stop(0);
    }

    // ---- two people --------------------------------------------------------------------------

    @Test
    void aPersonWithExpertGetsTheExpertToolsAndOneWithoutGetsTheFallbacksTools() {
        PersonToolLists lists = lists();
        CallerCredentialConfig config = config(List.of(url(searchServer)));

        assertEquals(EXPERT_TOOLS, allowed(lists, config, "conv-alice", "alice"));
        assertEquals(SEARCH_TOOLS, allowed(lists, config, "conv-bob", "bob"));
    }

    @Test
    void aRefusalWithNoFallbackGivesNoToolsAndNeverTheSharedList() {
        PersonToolLists lists = lists();

        assertEquals(Set.of(), allowed(lists, config(List.of()), "conv-bob", "bob"));
        assertEquals(EXPERT_TOOLS, allowed(lists, config(List.of()), "conv-alice", "alice"));
    }

    @Test
    void a401IsTreatedLikeA403() {
        expertStatus.put("Bearer " + BOB_TOKEN, 401);

        assertEquals(SEARCH_TOOLS, allowed(lists(), config(List.of(url(searchServer))), "conv-bob", "bob"));
        assertEquals(Set.of(), allowed(lists(), config(List.of()), "conv-bob", "bob"));
    }

    @Test
    void aPersonWithNoCredentialGetsNoTools() {
        leaseStatus.put("conv-bob", 404);

        assertEquals(Set.of(), allowed(lists(), config(List.of(url(searchServer))), "conv-bob", "bob"));
        assertEquals(0, expertLists.get() + searchLists.get(), "no token, no upstream request");
    }

    @Test
    void aPrincipalThatDoesNotOwnTheConversationGetsNothingEvenWhenAnotherPersonsAnswerIsCached() {
        PersonToolLists lists = lists();
        CallerCredentialConfig config = config(List.of());
        assertEquals(EXPERT_TOOLS, allowed(lists, config, "conv-alice", "alice"));
        leaseStatus.put("conv-bob", 403);

        assertEquals(Set.of(), allowed(lists, config, "conv-bob", "alice"),
            "alice's principal on bob's conversation is not vouched for by the broker");
    }

    @Test
    void anUpstreamFailureIsNotAnAnswerAndKeepsNoFallbackListForThePerson() {
        expertStatus.put("Bearer " + BOB_TOKEN, 500);

        assertEquals(Set.of(), allowed(lists(), config(List.of(url(searchServer))), "conv-bob", "bob"),
            "a server error at the primary is not a refusal, so the fallback's shorter list is not taken");
        assertEquals(0, searchLists.get());
    }

    // ---- the cache ---------------------------------------------------------------------------

    @Test
    void anAnswerIsCachedPerPersonButTheLeaseIsAskedEveryTime() {
        PersonToolLists lists = lists();
        CallerCredentialConfig config = config(List.of());

        allowed(lists, config, "conv-alice", "alice");
        allowed(lists, config, "conv-alice", "alice");
        allowed(lists, config, "conv-bob", "bob");
        allowed(lists, config, "conv-bob", "bob");

        assertEquals(1, expertLists.get(), "alice is listed once; bob's token is refused before any listing");
        assertEquals(1, refusals.get(), "bob's refusal is cached too, so one request asked the server");
        assertEquals(4, leasedConversations.size(), "the broker vouches for the person on every request");
    }

    @Test
    void anAnswerIsKeptForTheTimeThenAskedAgain() {
        PersonToolLists lists = lists();
        CallerCredentialConfig config = config(List.of());
        allowed(lists, config, "conv-alice", "alice");

        clock.advance(Duration.ofMinutes(3).plusSeconds(59));
        allowed(lists, config, "conv-alice", "alice");
        awaitTrue(() -> expertLists.get() == 2);
        clock.advance(Duration.ofMinutes(5));
        allowed(lists, config, "conv-alice", "alice");

        assertEquals(3, expertLists.get());
    }

    @Test
    void anAnswerPastHalfItsTimeIsServedAtOnceAndRefreshedInTheBackground() {
        PersonToolLists lists = lists();
        CallerCredentialConfig config = config(List.of());
        allowed(lists, config, "conv-alice", "alice");
        expertStatus.put("Bearer " + ALICE_TOKEN, 200);

        clock.advance(Duration.ofMinutes(2).plusSeconds(1));
        Set<String> served = allowed(lists, config, "conv-alice", "alice");

        assertEquals(EXPERT_TOOLS, served);
        awaitTrue(() -> expertLists.get() == 2);
    }

    @Test
    void whenTheServerCannotSayTheEarlierAnswerForTheSamePersonIsKeptForTwiceTheTime() {
        PersonToolLists lists = lists();
        CallerCredentialConfig config = config(List.of());
        allowed(lists, config, "conv-alice", "alice");
        expertStatus.put("Bearer " + ALICE_TOKEN, 500);

        clock.advance(Duration.ofMinutes(5));
        assertEquals(EXPERT_TOOLS, allowed(lists, config, "conv-alice", "alice"));
        clock.advance(Duration.ofMinutes(4));
        assertEquals(Set.of(), allowed(lists, config, "conv-alice", "alice"));
    }

    @Test
    void aPersonWhoseConnectionEndedLosesTheEntryAndAskedAgainAfterReconnectingIsListedAnew() {
        PersonToolLists lists = lists();
        CallerCredentialConfig config = config(List.of());
        allowed(lists, config, "conv-alice", "alice");
        assertEquals(1, lists.size());

        leaseStatus.put("conv-alice", 410);
        assertEquals(Set.of(), allowed(lists, config, "conv-alice", "alice"));
        assertEquals(0, lists.size(), "the broker said the connection ended");

        leaseStatus.put("conv-alice", 200);
        assertEquals(EXPERT_TOOLS, allowed(lists, config, "conv-alice", "alice"));
        assertEquals(2, expertLists.get());
    }

    @Test
    void aBrokerThatCannotAnswerGivesNoToolsAndKeepsTheEntry() {
        PersonToolLists lists = lists();
        CallerCredentialConfig config = config(List.of());
        allowed(lists, config, "conv-alice", "alice");

        leaseStatus.put("conv-alice", 503);
        assertEquals(Set.of(), allowed(lists, config, "conv-alice", "alice"));
        assertEquals(1, lists.size());
    }

    @Test
    void aReplacedTokenDoesNotReuseTheAnswerMadeWithTheOldOne() {
        PersonToolLists lists = lists();
        CallerCredentialConfig config = config(List.of());
        allowed(lists, config, "conv-alice", "alice");

        leaseEnds.put("conv-alice", Instant.now().plusSeconds(7200));
        allowed(lists, config, "conv-alice", "alice");

        assertEquals(2, expertLists.get());
    }

    @Test
    void anEarlierAnswerIsNotServedToAPersonWhoReconnectedAnotherAccountWhenTheServerCannotSay() {
        PersonToolLists lists = lists();
        CallerCredentialConfig config = config(List.of());
        allowed(lists, config, "conv-alice", "alice");
        leaseEnds.put("conv-alice", Instant.now().plusSeconds(7200));
        expertStatus.put("Bearer " + ALICE_TOKEN, 500);

        clock.advance(Duration.ofMinutes(5));

        assertEquals(Set.of(), allowed(lists, config, "conv-alice", "alice"),
            "the old answer was made with another token");
    }

    @Test
    void aLeaseWithNoEndTimeIsNeverCachedBecauseALaterTokenCouldNotBeToldFromIt() {
        PersonToolLists lists = lists();
        CallerCredentialConfig config = config(List.of());
        leaseNoEnd = true;

        assertEquals(EXPERT_TOOLS, allowed(lists, config, "conv-alice", "alice"));
        assertEquals(EXPERT_TOOLS, allowed(lists, config, "conv-alice", "alice"));

        assertEquals(2, expertLists.get());
        assertEquals(0, lists.size());
    }

    @Test
    void aRefreshThatWasInFlightWhenTheConnectionEndedDoesNotPutTheAnswerBack() throws Exception {
        java.util.concurrent.CountDownLatch release = new java.util.concurrent.CountDownLatch(1);
        java.util.concurrent.CountDownLatch settled = new java.util.concurrent.CountDownLatch(1);
        AtomicInteger asked = new AtomicInteger();
        CallerCredentialCaller slow = new CallerCredentialCaller(properties, WebClient.builder(), mapper) {
            @Override
            Mono<Listing> listTools(String url, CallerCredentialConfig c, CredentialLeaseClient.Granted g) {
                if (asked.incrementAndGet() == 1) {
                    return Mono.just(new Listed(Set.of("search")));
                }
                return Mono.fromCallable(() -> {
                    release.await();
                    return (Listing) new Listed(Set.of("search"));
                }).subscribeOn(reactor.core.scheduler.Schedulers.boundedElastic())
                        .doFinally(signal -> settled.countDown());
            }
        };
        PersonToolLists lists = new PersonToolLists(properties.getPersonTools(), slow, clock);
        CallerCredentialConfig config = config(List.of());
        allowed(lists, config, "conv-alice", "alice");
        clock.advance(Duration.ofMinutes(2).plusSeconds(1));
        allowed(lists, config, "conv-alice", "alice");
        awaitTrue(() -> asked.get() == 2);

        leaseStatus.put("conv-alice", 410);
        allowed(lists, config, "conv-alice", "alice");
        release.countDown();
        assertTrue(settled.await(5, java.util.concurrent.TimeUnit.SECONDS), "the refresh ended, completed or cancelled");

        assertEquals(0, lists.size(), "the cancelled refresh must not re-insert what the connection's end evicted");
    }

    @Test
    void theNumberOfAnswersKeptIsCapped() {
        properties.getPersonTools().setMaxEntries(2);
        PersonToolLists lists = lists();
        CallerCredentialConfig config = config(List.of());
        for (int i = 0; i < 4; i++) {
            grant("conv-p" + i, "TOKEN-P" + i);
            clock.advance(Duration.ofSeconds(1));
            allowed(lists, config, "conv-p" + i, "p" + i);
        }

        assertEquals(2, lists.size());
    }

    @Test
    void evictingAServerDropsItsAnswers() {
        PersonToolLists lists = lists();
        allowed(lists, config(List.of()), "conv-alice", "alice");
        allowed(lists, config(List.of()), "conv-bob", "bob");

        lists.evictServer("srv");

        assertEquals(0, lists.size());
    }

    // ---- declared requirements ---------------------------------------------------------------

    @Test
    void aDeclaredRequirementHidesAToolFromAPersonWhoseConnectionLacksTheScope() {
        grantAccount("conv-alice", ALICE_TOKEN, List.of("openid", "expert"));
        grantAccount("conv-bob", BOB_TOKEN, List.of("openid"));
        PersonToolLists lists = stubbedLists(Set.of("search", "ask_experts", "cite"));
        CallerCredentialConfig config = accountConfig(List.of(new ToolRequirement("ask_experts", List.of("expert"))));

        assertEquals(EXPERT_TOOLS, allowed(lists, config, "conv-alice", "alice"));
        assertEquals(SEARCH_TOOLS_PLUS_CITE, allowed(lists, config, "conv-bob", "bob"));
    }

    private static final Set<String> SEARCH_TOOLS_PLUS_CITE = Set.of("search", "cite");

    @Test
    void aRequirementNeedsEveryListedScopeAndAPersonWithNoneKnownMeetsNone() {
        grantAccount("conv-alice", ALICE_TOKEN, List.of("expert"));
        grantAccount("conv-bob", BOB_TOKEN, List.of());
        PersonToolLists lists = stubbedLists(Set.of("search", "ask_experts"));
        CallerCredentialConfig config = accountConfig(
            List.of(new ToolRequirement("ask_experts", List.of("expert", "write"))));

        assertEquals(Set.of("search"), allowed(lists, config, "conv-alice", "alice"));
        assertEquals(Set.of("search"), allowed(lists, config, "conv-bob", "bob"));
    }

    @Test
    void requirementsAreCheckedAgainstTheScopesOfEachRequestNotTheCachedOnes() {
        grantAccount("conv-alice", ALICE_TOKEN, List.of("expert"));
        PersonToolLists lists = stubbedLists(Set.of("search", "ask_experts"));
        CallerCredentialConfig config = accountConfig(List.of(new ToolRequirement("ask_experts", List.of("expert"))));
        assertEquals(Set.of("search", "ask_experts"), allowed(lists, config, "conv-alice", "alice"));

        leaseScopes.put("conv-alice", List.of());

        assertEquals(Set.of("search"), allowed(lists, config, "conv-alice", "alice"));
    }

    // ---- no token anywhere -------------------------------------------------------------------

    @Test
    void noTokenReachesALogLineOrAnException() {
        PersonToolLists lists = lists();
        CallerCredentialConfig config = config(List.of(url(searchServer)));
        allowed(lists, config, "conv-alice", "alice");
        allowed(lists, config, "conv-bob", "bob");
        leaseStatus.put("conv-alice", 410);
        allowed(lists, config, "conv-alice", "alice");

        root.detachAppender(logs);
        List<String> everything = new ArrayList<>();
        CapturedLogs.events(logs).forEach(e -> {
            everything.add(e.getFormattedMessage());
            everything.add(String.valueOf(e.getThrowableProxy()));
            everything.add(String.valueOf(e.getArgumentArray() == null ? "" : java.util.Arrays.asList(e.getArgumentArray())));
        });
        assertFalse(everything.isEmpty());
        everything.forEach(text -> {
            assertFalse(text.contains(ALICE_TOKEN), "found a token in: " + text);
            assertFalse(text.contains(BOB_TOKEN), "found a token in: " + text);
            assertFalse(text.contains(SA_TOKEN), "found the service account token in: " + text);
        });
    }

    // ---- helpers -----------------------------------------------------------------------------

    private PersonToolLists lists() {
        return new PersonToolLists(properties.getPersonTools(),
            new CallerCredentialCaller(properties, WebClient.builder(), mapper), clock);
    }

    /** Lists whose upstream answer is fixed, so a connected account's https-only token hosts need no TLS server. */
    private PersonToolLists stubbedLists(Set<String> upstream) {
        CallerCredentialCaller caller = new CallerCredentialCaller(properties, WebClient.builder(), mapper) {
            @Override
            Mono<Listing> listTools(String primaryUrl, CallerCredentialConfig config,
                                    CredentialLeaseClient.Granted granted) {
                return Mono.just(new Listed(upstream));
            }
        };
        return new PersonToolLists(properties.getPersonTools(), caller, clock);
    }

    private Set<String> allowed(PersonToolLists lists, CallerCredentialConfig config, String conversation,
                                String principal) {
        Set<String> names = lists.allowedTools("srv", url(expertServer), config,
            new CallerIdentity(conversation, principal)).block(Duration.ofSeconds(30));
        return names == null ? Set.of() : names;
    }

    private static CallerCredentialConfig config(List<String> fallbacks) {
        return new CallerCredentialConfig(Mode.REQUIRED, null, "oreilly", "O'Reilly", fallbacks, false);
    }

    private CallerCredentialConfig accountConfig(List<ToolRequirement> requirements) {
        return new CallerCredentialConfig(Mode.REQUIRED, null, null, "Library", List.of(), false, "library",
            requirements);
    }

    private void grant(String conversation, String token) {
        leaseStatus.put(conversation, 200);
        leaseToken.put(conversation, token);
        leaseEnds.put(conversation, Instant.now().plusSeconds(3600));
        leaseScopes.remove(conversation);
    }

    private void grantAccount(String conversation, String token, List<String> scopes) {
        grant(conversation, token);
        leaseScopes.put(conversation, scopes);
    }

    private static String base(HttpServer server) {
        return "http://127.0.0.1:" + server.getAddress().getPort();
    }

    private static String url(HttpServer server) {
        return base(server) + "/mcp";
    }

    private HttpServer broker() throws IOException {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/internal/v1/lease", exchange -> {
            JsonNode body = mapper.readTree(exchange.getRequestBody());
            String conversation = body.path("conversationId").asText();
            leasedConversations.add(conversation);
            int status = leaseStatus.getOrDefault(conversation, 404);
            String json = status == 200 ? mapper.writeValueAsString(leaseBody(conversation)) : "{}";
            reply(exchange, status, json);
        });
        server.setExecutor(Executors.newCachedThreadPool());
        server.start();
        return server;
    }

    private volatile boolean leaseNoEnd;

    private Map<String, Object> leaseBody(String conversation) {
        var body = new java.util.LinkedHashMap<String, Object>();
        body.put("token", leaseToken.get(conversation));
        if (!leaseNoEnd) {
            body.put("expiresAt", leaseEnds.get(conversation).toString());
        }
        if (leaseScopes.containsKey(conversation)) {
            body.put("tokenHosts", List.of("example.org"));
            body.put("scopes", leaseScopes.get(conversation));
        }
        return body;
    }

    private HttpServer upstream(boolean expert) throws IOException {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", exchange -> serve(exchange, expert));
        server.setExecutor(Executors.newCachedThreadPool());
        server.start();
        return server;
    }

    private void serve(HttpExchange exchange, boolean expert) throws IOException {
        String auth = exchange.getRequestHeaders().getFirst("Authorization");
        if ("DELETE".equals(exchange.getRequestMethod())) {
            reply(exchange, 200, "{}");
            return;
        }
        if (FakeMcp.answeredNonPost(exchange)) {
            return;
        }
        JsonNode request = mapper.readTree(exchange.getRequestBody());
        String method = request.path("method").asText();
        int status = expert ? expertStatus.getOrDefault(String.valueOf(auth), 200) : 200;
        if (status != 200) {
            if ("initialize".equals(method)) {
                refusals.incrementAndGet();
            }
            reply(exchange, status, "{\"message\":\"Expert is not in this plan\"}");
        } else if (request.get("id") == null || request.get("id").isNull()) {
            reply(exchange, 202, "");
        } else {
            if ("tools/list".equals(method)) {
                (expert ? expertLists : searchLists).incrementAndGet();
            }
            exchange.getResponseHeaders().add("Mcp-Session-Id", "s-1");
            reply(exchange, 200, mapper.writeValueAsString(Map.of("jsonrpc", "2.0", "id", request.get("id"),
                "result", resultFor(method, expert))));
        }
    }

    private static Object resultFor(String method, boolean expert) {
        if ("tools/list".equals(method)) {
            List<Map<String, Object>> tools = new ArrayList<>();
            (expert ? EXPERT_TOOLS : SEARCH_TOOLS).stream().sorted().forEach(name ->
                tools.add(Map.of("name", name, "description", name, "inputSchema", Map.of("type", "object"))));
            return Map.of("tools", tools);
        }
        return Map.of("protocolVersion", "2024-11-05", "capabilities", Map.of("tools", Map.of()),
            "serverInfo", Map.of("name", "fake", "version", "1"));
    }

    private static void reply(HttpExchange exchange, int status, String body) throws IOException {
        byte[] bytes = body.getBytes(StandardCharsets.UTF_8);
        exchange.getResponseHeaders().set("Content-Type", "application/json");
        if (bytes.length == 0) {
            exchange.sendResponseHeaders(status, -1);
            exchange.close();
            return;
        }
        exchange.sendResponseHeaders(status, bytes.length);
        try (OutputStream out = exchange.getResponseBody()) {
            out.write(bytes);
        }
    }

    private static void awaitTrue(BooleanSupplier condition) {
        Boolean met = Mono.fromSupplier(condition::getAsBoolean)
            .filter(Boolean::booleanValue)
            .repeatWhenEmpty(300, attempts -> attempts.delayElements(Duration.ofMillis(50)))
            .block(Duration.ofSeconds(20));
        assertTrue(Boolean.TRUE.equals(met), "timed out waiting for the background refresh");
    }
}
