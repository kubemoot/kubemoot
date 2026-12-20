package ai.kubemoot.placement;

import ai.kubemoot.agent.modelserver.AgentIdentity;
import ai.kubemoot.agent.modelserver.PlacementWire;
import ai.kubemoot.agent.modelserver.WireFields;
import ai.kubemoot.agent.modelserver.PlacementWire.PlaceRequest;
import ai.kubemoot.placement.PlacementEngine.Result;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ArrayNode;
import com.fasterxml.jackson.databind.node.ObjectNode;
import io.micrometer.core.instrument.Counter;
import io.micrometer.core.instrument.MeterRegistry;
import io.micrometer.core.instrument.Timer;
import jakarta.inject.Inject;
import jakarta.ws.rs.Consumes;
import jakarta.ws.rs.DELETE;
import jakarta.ws.rs.GET;
import jakarta.ws.rs.POST;
import jakarta.ws.rs.Path;
import jakarta.ws.rs.PathParam;
import jakarta.ws.rs.Produces;
import jakarta.ws.rs.QueryParam;
import jakarta.ws.rs.core.MediaType;
import jakarta.ws.rs.core.Response;

import java.time.Duration;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.CompletionStage;
import java.util.concurrent.ConcurrentHashMap;
import java.util.function.Supplier;

/**
 * The placement API, version 1. Every call is JSON; every reply is JSON.
 *
 * <ul>
 *   <li>{@code POST /place}: places one call. 200 with where it runs and the claimed ticket, or 409
 *       with a refusal code: {@code kubemoot_no_fit} (busy, wait for a capacity change),
 *       {@code model-too-large}, {@code no-server-has-model}, {@code prompt-too-large} (no wait
 *       will place it), or {@code budget_exhausted} (the Moot has used its budget for this window).
 *       {@code /plan} and {@code /take} answer the same 409 {@code budget_exhausted}. The namespace the
 *       budget is read for is supplied by the caller.</li>
 *   <li>{@code POST /release}: gives a ticket back, with the call's token counts and duration, which count
 *       against the budget of the namespace that claimed it.</li>
 *   <li>{@code POST /threads/{id}/plan}, {@code POST /threads/{id}/take}, {@code DELETE /threads/{id}}:
 *       the plan made when the coordinator selects an agent for a thread, handed to its first call, or
 *       released when the thread ends.</li>
 *   <li>{@code POST /threads/{id}/call-started}, {@code POST /waits}: the demand a caller adds to the
 *       shared view.</li>
 *   <li>{@code GET /capacity}, {@code POST /capacity/await}: the change counter a caller waits on when
 *       its call found no room.</li>
 *   <li>{@code POST /outcomes}, {@code POST /failures}, {@code POST /residency}: what happened after a call.</li>
 *   <li>{@code GET /tickets}: the tickets held now.</li>
 * </ul>
 *
 * <p>Only the leader answers; a standby answers 503 {@code not_leader} (see {@link LeaderFilter}).</p>
 */
@Path("/placement/v1")
@Consumes(MediaType.APPLICATION_JSON)
@Produces(MediaType.APPLICATION_JSON)
public class PlacementResource {

    private static final String OP_PLACE = "place";
    private static final Duration MAX_AWAIT = Duration.ofSeconds(30);

    private final PlacementEngine engine;
    private final CapacityVersion capacity;
    private final TicketTable table;
    private final ObjectMapper mapper;
    private final MeterRegistry registry;
    private final MootBudgetMeter budget;
    private final Map<String, Timer> timers = new ConcurrentHashMap<>();
    private final Map<String, Counter> counters = new ConcurrentHashMap<>();
    private final TicketOwners owners = new TicketOwners();

    @Inject
    public PlacementResource(PlacementEngine engine, CapacityVersion capacity, TicketTable table,
                             ObjectMapper mapper, MeterRegistry registry, MootBudgetMeter budget) {
        this.budget = budget;
        this.engine = engine;
        this.capacity = capacity;
        this.table = table;
        this.mapper = mapper;
        this.registry = registry;
    }

    @POST
    @Path("/place")
    public Response place(JsonNode body) {
        return timed(OP_PLACE, () -> {
            Optional<Response> refused = budgetRefusal(OP_PLACE, body.path(WireFields.NAMESPACE).asText(""));
            if (refused.isPresent()) {
                return refused.get();
            }
            PlaceRequest request = parse(body);
            Result result = engine.place(request);
            count(OP_PLACE, result.reply() != null ? "placed" : result.refusal().code());
            if (result.reply() != null) {
                owners.claimed(result.reply().ticket().ticketId(), request.identity().namespace());
                return Response.ok(PlacementWire.replyJson(mapper, result.reply())).build();
            }
            return Response.status(Response.Status.CONFLICT)
                    .entity(PlacementWire.refusalJson(mapper, result.refusal())).build();
        });
    }

    @POST
    @Path("/release")
    public Response release(JsonNode body) {
        return timed("release", () -> {
            String ticket = body.path("ticket").asText("");
            // the release is the call's report: its usage counts against the namespace that claimed the ticket,
            // once: a repeated release, or one of a ticket this process never held, counts only when the caller
            // names the namespace and the ticket was not released here before
            boolean already = owners.wasReleased(ticket);
            String named = body.path(WireFields.NAMESPACE).asText("");
            String claimant = owners.released(ticket).orElse(named);
            boolean held = engine.release(ticket);
            count("release", held ? "released" : "unknown");
            if (held || (!named.isEmpty() && !already)) {
                recordUsage(claimant, body);
            }
            return Response.noContent().build();
        });
    }

    @POST
    @Path("/threads/{threadId}/plan")
    public Response plan(@PathParam("threadId") String threadId, JsonNode body) {
        return timed("plan", () -> {
            PlaceRequest base = parse(body);
            // a plan claims a ticket and can start a model load, so a Moot over budget plans nothing
            Optional<Response> refused = budgetRefusal("plan", base.identity().namespace());
            if (refused.isPresent()) {
                return refused.get();
            }
            PlaceRequest request = new PlaceRequest(base.identity(), threadId, base.phase(), base.policy(),
                    base.models(), base.promptTokens(), base.mayUnload(), base.maxOutputTokens(), base.promptChars());
            List<String> candidates = new ArrayList<>();
            body.path("candidates").forEach(c -> candidates.add(c.asText()));
            engine.plan(request, body.path("selectedAtMs").asLong(System.currentTimeMillis()), candidates);
            return Response.accepted().build();
        });
    }

    @POST
    @Path("/threads/{threadId}/take")
    public Response take(@PathParam("threadId") String threadId, JsonNode body) {
        return timed("take", () -> {
            AgentIdentity identity = PlacementWire.identityFrom(body);
            Optional<Response> refused = budgetRefusal("take", identity.namespace());
            if (refused.isPresent()) {
                // the plan was made while the budget stood: its claim is given back, and the call is placed (and refused) afresh
                engine.releaseThread(identity, threadId);
                return refused.get();
            }
            return engine.take(identity, threadId).map(r -> {
                owners.claimed(r.ticket().ticketId(), identity.namespace());
                return Response.ok(PlacementWire.replyJson(mapper, r)).build();
            }).orElseGet(() -> Response.noContent().build());
        });
    }

    @DELETE
    @Path("/threads/{threadId}")
    public Response releaseThread(@PathParam("threadId") String threadId, @QueryParam("namespace") String namespace,
                                  @QueryParam("crew") String crew, @QueryParam("agent") String agent) {
        return timed("release-thread", () -> {
            engine.releaseThread(new AgentIdentity(namespace, agent, crew), threadId);
            return Response.noContent().build();
        });
    }

    @POST
    @Path("/threads/{threadId}/call-started")
    public Response callStarted(@PathParam("threadId") String threadId, JsonNode body) {
        return timed("call-started", () -> {
            engine.callStarted(PlacementWire.identityFrom(body), threadId, body.path(WireFields.MODEL).asText(""));
            return Response.noContent().build();
        });
    }

    @POST
    @Path("/waits")
    public Response waits(JsonNode body) {
        return timed("waits", () -> {
            engine.waiting(PlacementWire.identityFrom(body), body.path(WireFields.MODEL).asText(""),
                    body.path("active").asBoolean(false));
            return Response.noContent().build();
        });
    }

    @POST
    @Path("/outcomes")
    public Response outcomes(JsonNode body) {
        return timed("outcomes", () -> {
            String model = body.hasNonNull(WireFields.MODEL) ? body.path(WireFields.MODEL).asText() : null;
            long durationMs = body.path("durationMs").asLong(0L);
            String server = body.path(WireFields.SERVER).asText("");
            if (!server.isEmpty()) {
                // a report from a call that skipped placement names no server: it only counts against the budget
                engine.outcome(server, model, durationMs, body.path("ok").asBoolean(true));
            }
            recordUsage(body.path(WireFields.NAMESPACE).asText(""), body);
            return Response.noContent().build();
        });
    }

    @POST
    @Path("/failures")
    public Response failures(JsonNode body) {
        return timed("failures", () -> {
            engine.failure(body.path(WireFields.SERVER).asText(""));
            return Response.noContent().build();
        });
    }

    @POST
    @Path("/residency")
    public Response residency(JsonNode body) {
        return timed("residency", () -> {
            engine.residency(body.path(WireFields.SERVER).asText(""), body.path(WireFields.MODEL).asText(""),
                    body.path("footprintMiB").asLong(0L));
            return Response.noContent().build();
        });
    }

    @GET
    @Path("/capacity")
    public Response capacity() {
        ObjectNode n = mapper.createObjectNode();
        n.put("version", capacity.current());
        return Response.ok(n).build();
    }

    /** Stays open until the capacity version differs from {@code seen}, or {@code maxWaitMs} passes. */
    @POST
    @Path("/capacity/await")
    public CompletionStage<Response> awaitCapacity(JsonNode body) {
        long seen = body.path("seen").asLong(-1L);
        Duration max = Duration.ofMillis(Math.max(0L, Math.min(body.path("maxWaitMs").asLong(25_000L),
                MAX_AWAIT.toMillis())));
        return capacity.awaitChange(seen, max).thenApply(version -> {
            ObjectNode n = mapper.createObjectNode();
            n.put("version", version);
            n.put("changed", version != seen);
            return Response.ok(n).build();
        });
    }

    /** The server-state documents the operator publishes, for agents that hold no grant on the cluster bucket. */
    @GET
    @Path("/servers")
    public Response servers() {
        return timed("servers", () -> {
            ArrayNode out = mapper.createArrayNode();
            engine.serverDocuments().forEach(out::add);
            return Response.ok(out).build();
        });
    }

    @GET
    @Path("/tickets")
    public Response tickets() {
        ArrayNode out = mapper.createArrayNode();
        for (var e : table.snapshot()) {
            ObjectNode n = out.addObject();
            n.put("key", e.key());
            n.put("revision", e.revision());
            n.set("doc", e.doc());
        }
        return Response.ok(out).build();
    }

    // ---- instrumentation ----

    private Response timed(String op, Supplier<Response> action) {
        Timer timer = timers.computeIfAbsent(op, o -> Timer.builder("kubemoot_placement_duration_seconds")
                .description("How long the placement service took to answer, by operation")
                .publishPercentileHistogram().tag("op", o).register(registry));
        return timer.record(action);
    }

    private void count(String op, String result) {
        counters.computeIfAbsent(op + "|" + result, k -> Counter.builder("kubemoot_placement_requests_total")
                .description("Placement requests by operation and result")
                .tag("op", op).tag("result", result).register(registry)).increment();
    }

    /** The request in {@code body}; a request that names no model is answered 400. */
    private static PlaceRequest parse(JsonNode body) {
        try {
            return PlacementWire.requestFrom(body);
        } catch (IllegalArgumentException e) {
            throw new ErrorMappers.InvalidRequestException(e.getMessage());
        }
    }

    /** Adds the usage in a call report (the server's token counts and the call's duration) to the namespace's budget. */
    private void recordUsage(String namespace, JsonNode report) {
        budget.addUse(namespace,
                Math.max(0L, report.path(WireFields.PROMPT_TOKENS).asLong(0L))
                        + Math.max(0L, report.path(WireFields.COMPLETION_TOKENS).asLong(0L)),
                Math.max(0L, report.path("durationMs").asLong(0L)));
    }

    /** The 409 that stops a call or a plan of a namespace whose budget has run out; empty when it may go on. */
    private Optional<Response> budgetRefusal(String op, String namespace) {
        return budget.check(namespace).map(e -> {
            count(op, WireFields.BUDGET_EXHAUSTED);
            return Response.status(Response.Status.CONFLICT).entity(budgetRefusalBody(e)).build();
        });
    }

    /** The refusal body of a call the Moot's budget stops: the dimension, the figures and when the window resets. */
    private ObjectNode budgetRefusalBody(MootBudgetLedger.Exhausted e) {
        String resets = java.time.Instant.ofEpochMilli(e.resetsAtMs()).toString();
        ObjectNode n = mapper.createObjectNode();
        n.put("code", WireFields.BUDGET_EXHAUSTED);
        n.put(WireFields.REASON, "the Moot's " + e.dimension() + " budget is used (" + e.used() + " of "
                + e.limit() + "); the window resets at " + resets);
        n.put(WireFields.DIMENSION, e.dimension());
        n.put(WireFields.USED, e.used());
        n.put(WireFields.LIMIT, e.limit());
        n.put(WireFields.RESETS_AT, resets);
        return n;
    }
}
