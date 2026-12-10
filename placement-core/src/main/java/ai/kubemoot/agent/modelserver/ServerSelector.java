package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.nats.NatsLink;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.nats.client.Connection;
import io.nats.client.KeyValue;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.inject.Inject;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.time.Duration;
import java.time.Instant;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.Map;
import java.util.Set;
import java.util.Comparator;
import java.util.List;
import java.util.Optional;
import java.util.concurrent.atomic.AtomicReference;

/**
 * Just-in-time server selection for inference calls.
 *
 * Reads the {@code kubemoot_server_state} NATS KV bucket on each call,
 * filters to ready servers that have the desired model loaded (warm),
 * and picks the one with the lowest saturation ratio (activeCount /
 * maxParallel). Cold-model servers are a fallback when no warm
 * server is available.
 *
 * Design context: this is the JIT-scheduling primitive replacing the
 * operator's static per-Agent server binding. See
 * tasks/notes/Epic - JIT GPU Scheduling.md and the
 * [[feedback_jit_gpu_scheduling]] memory for the architectural intent.
 * Bin-packing across servers is now emergent — each call picks the
 * freest server given current shared state, just like kube-scheduler
 * picks the best Node when a Pod becomes Pending.
 *
 * <h3>Claims</h3>
 * Each call holds a ticket in the {@link TicketManager} bucket while it runs,
 * and the in-flight count per server comes from those tickets. A claim is
 * written first and verified after: the VRAM budget for every claim, and the
 * free call slot for a warm claim admitted because a slot was free
 * ({@link Mode#WARM_FREE_SLOT}, {@link Mode#ROOM}), whether the copy is resident
 * or still loading. Concurrent claimers that read the same free
 * slot are ordered by the tickets' KV revisions, so only as many keep the
 * server as it has slots; the rest release and try the next candidate.
 *
 * <h3>Caching</h3>
 * The KV reads are sub-millisecond on a warm NATS connection, but during
 * a burst of concurrent inference calls (the tooler fan-out phase
 * fires N agents in parallel), they'd hammer NATS. A short in-memory
 * cache (200ms TTL) absorbs that without making the state meaningfully
 * stale — server load doesn't change faster than one inference per
 * 200ms anyway.
 *
 * <h3>Fallback</h3>
 * NATS unreachable or bucket empty → returns Optional.empty(); callers
 * fall back to their current static endpoint. Never blocks an inference
 * call on NATS health.
 */
@ApplicationScoped
public class ServerSelector {

    private static final String QUANTIZATION = "quantization";

    private static final Logger log = LoggerFactory.getLogger(ServerSelector.class);

    /** The NATS KV bucket the operator publishes each ModelServer's state in; must match the operator's ServerStateBucket. */
    public static final String STATE_BUCKET = "kubemoot_server_state";

    /** In-memory cache TTL for KV reads to absorb burst load. */
    private static final Duration CACHE_TTL = Duration.ofMillis(200);

    /**
     * Ignore server-state entries whose {@code lastProbedAt} is older than this.
     * The operator probes every ~30s; an entry minutes stale is an orphan (deleted
     * ModelServer CR whose KV state was never reaped, or a leftover test fixture)
     * and must not be ranked - it pollutes placement with a phantom GPU. Generous
     * (10x the probe cycle) so a momentary operator hiccup never drops a real one.
     */
    static final Duration STATE_STALE_AFTER = Duration.ofMinutes(5);

    /** True when a server-state lastProbedAt timestamp is older than {@link #STATE_STALE_AFTER}. */
    static boolean isStaleState(String lastProbedAt) {
        if (lastProbedAt == null || lastProbedAt.isEmpty()) return false; // unknown - tolerant, keep
        try {
            return Instant.parse(lastProbedAt).isBefore(Instant.now().minus(STATE_STALE_AFTER));
        } catch (Exception e) {
            return false; // unparseable - keep rather than over-filter
        }
    }

    private final NatsLink natsProvider;
    private final ObjectMapper objectMapper;
    private final TicketManager ticketManager;
    private final FitPredictor fitPredictor;
    /** The model server's lifecycle driver: concurrency and model-switch costs. */
    private final EngineDriver driver;
    /** Asks the operator to wake and sleep models; null without NATS. */
    private final AtomicReference<ModelLifecycle> lifecycle = new AtomicReference<>();
    /** Per-engine drivers that ask the operator to load and release models, for every engine but Ollama. */
    private final java.util.concurrent.ConcurrentMap<String, EngineDriver> noLifecycle =
            new java.util.concurrent.ConcurrentHashMap<>();
    /**
     * Default predictor for the static rankCandidates path when no predictor
     * is supplied. v2 uses the learning impl; v1 baseline is reachable by
     * tests via {@link StaticFitPredictor} directly.
     */
    static final FitPredictor DEFAULT_PREDICTOR = new LearningFitPredictor();

    /** The error from the last failed server-state read; null after a successful read. */
    private volatile String lastReadError;

    /** Where the state documents come from; null reads the NATS bucket. */
    private final AtomicReference<StateDocuments> documentSource = new AtomicReference<>();

    /**
     * Why the last {@link #readState} returned nothing, when it was a read error
     * rather than an empty bucket; empty when the last read succeeded.
     */
    public Optional<String> lastReadError() {
        return Optional.ofNullable(lastReadError);
    }

    /** Cached snapshot of all server states; refreshed on TTL expiry. */
    private final AtomicReference<CachedSnapshot> cache = new AtomicReference<>();

    /**
     * Self-observed recent latency per server endpoint, in milliseconds.
     * Captures the agent's actual experience calling each server —
     * which catches false-warm situations (state says model loaded but
     * ollama actually evicted and cold-loads on the next call). Updated
     * via {@link #recordObservedLatency} after each call; consulted in
     * the ranking to penalise servers that recently took long.
     *
     * Self-correcting: a single bad call records the slowness, the next
     * pick avoids that server, the bad server gets a chance to
     * recover (its entry decays over time), the loop balances.
     *
     * EMA-smoothed via {@link #LATENCY_EMA_ALPHA} so a single fast/slow
     * call doesn't whipsaw the scoring. Initial observations carry
     * weight 1.0 (first sample is the EMA seed).
     */
    private final java.util.concurrent.ConcurrentHashMap<String, Double> recentLatency =
            new java.util.concurrent.ConcurrentHashMap<>();

    /** EMA smoothing factor — higher = more weight on recent observations. */
    private static final double LATENCY_EMA_ALPHA = 0.4;

    /**
     * Latency penalty scale, in saturation-ratio units per 1000ms. Tuned
     * so that a 30s observed latency adds ~3.0 saturation-equivalent
     * penalty, comparable to a server with 3 agents queued ahead. Picks
     * still prefer fresh-fast over saturated-fast, but a server that
     * just took 30s loses to a free alternative even if state says both
     * are warm.
     */
    private static final double LATENCY_PENALTY_PER_SECOND = 0.1;

    // ============================================================================
    // AI Circuit Breaker — Phase A of the post-d61647e9 reliability work.
    // ============================================================================
    //
    // When an Ollama instance returns 5xx or times out repeatedly (the wedge
    // case observed 2026-05-28 on rig1: HTTP 500 after 2 min on /api/chat with
    // GPU idle), the agent's static "filter by ready" doesn't help — the
    // operator's probe-time Ready field is updated on a 30s cycle, much
    // slower than the failure cadence. v2.1's recordObservedLatency
    // penalises the bad server on the score, but it still gets picked.
    //
    // The circuit breaker is a hard exclusion: after N consecutive failures
    // on a server within a sliding window, treat it as open (unhealthy)
    // for COOLDOWN_SECONDS and exclude it from rankCandidates. After the
    // cooldown, half-open — try one call; success closes the circuit,
    // failure re-opens for another cooldown window.
    //
    // Per-agent local. Faster reaction than operator-side aggregation, no
    // NATS coordination needed. Trade-off: each agent learns independently,
    // so a fleet-wide outage takes N failures × M agents to fully detect.
    // Per [[AI Circuit Breaker]] backlog card; this is the v1 inline cut.
    /** Failures within {@link #CIRCUIT_FAILURE_WINDOW} before the circuit opens. */
    static final int CIRCUIT_FAILURE_THRESHOLD = 3;
    /** Sliding window over which {@link #CIRCUIT_FAILURE_THRESHOLD} accumulates. */
    static final Duration CIRCUIT_FAILURE_WINDOW = Duration.ofSeconds(120);
    /** How long a server stays excluded after the circuit opens. */
    static final Duration CIRCUIT_COOLDOWN = Duration.ofSeconds(60);

    /** Per-server failure timestamps, head-trimmed to the sliding window on each access. */
    private final java.util.concurrent.ConcurrentHashMap<String, java.util.ArrayDeque<Instant>> recentFailures =
            new java.util.concurrent.ConcurrentHashMap<>();
    /** Per-server time the circuit was last opened. {@code null} entry == closed. */
    private final java.util.concurrent.ConcurrentHashMap<String, Instant> openedAt =
            new java.util.concurrent.ConcurrentHashMap<>();

    @Inject
    public ServerSelector(NatsLink natsProvider,
                            ObjectMapper objectMapper,
                            TicketManager ticketManager,
                            FitPredictor fitPredictor,
                            EngineDriver driver) {
        this.natsProvider = natsProvider;
        this.objectMapper = objectMapper;
        this.ticketManager = ticketManager;
        this.fitPredictor = fitPredictor;
        this.driver = driver != null ? driver : new OllamaDriver(null);
        this.lifecycle.set(natsProvider == null ? null : new NatsModelLifecycle(natsProvider, objectMapper, null));
    }

    /** Replaces the way this selector asks the operator to wake and sleep models. */
    public void useLifecycle(ModelLifecycle lifecycle) {
        this.lifecycle.set(lifecycle);
        noLifecycle.clear();
    }

    /**
     * v2 selection + claim — slot-based for warm models, headroom-based
     * for cold loads. See {@code kubemoot/docs/scheduler.md} —
     * "Update (2026-05-28): VRAM-headroom tickets".
     *
     * <h3>Why slot + headroom, not headroom alone</h3>
     * The 2026-05-28 v2 first cut treated the ticket as a VRAM
     * footprint reservation, with the call's footprint = the loaded
     * model size (e.g. 27 GiB for qwen3:32b). On a 32 GiB GPU with
     * the model already warm, that left only ~5 GiB of free headroom —
     * not enough for another 27 GiB claim — so every selection rejected
     * and fell back to the static endpoint. v1 behaviour, no bin-pack.
     *
     * The actual cost of a call differs by regime:
     * <ul>
     *   <li><b>Warm</b> (model already loaded): per-call scratch only
     *       (KV cache + activations, ~hundreds of MiB). Multiple
     *       concurrent calls share the loaded weights and serialize at
     *       Ollama's {@code num_parallel} gate. The right constraint
     *       is "do I have a free SLOT?" not "do I have N GiB free?".</li>
     *   <li><b>Cold</b> (model not loaded here): full model footprint
     *       must fit free VRAM to load + run. Headroom-based gate.</li>
     * </ul>
     *
     * So v2.1: each server passes one of two gates depending on its
     * warm/cold state for the requested model. Slot-count
     * ({@code activeTicketCount < maxParallel}) for warm; VRAM headroom
     * ({@code preTicketHeadroom − activeFootprint ≥ coldLoadFootprint})
     * for cold. Caller passes only the cold-load footprint; the warm
     * scratch is a constant ({@link #WARM_SCRATCH_MIB}).
     *
     * @param modelName            the LLM to serve this call
     * @param coldLoadFootprintMiB MiB needed to load the model from scratch
     *                              (used as the cold-load gate, and as the
     *                              ticket footprint when claiming on a cold
     *                              server). Caller derives from
     *                              {@code ServerState.footprintMiBFor(modelName)}
     *                              on any server that has it loaded, or
     *                              {@code Model.spec.vramMib} CR hint when none does.
     */
    public Optional<Pick> pickAndClaim(String modelName, long coldLoadFootprintMiB) {
        return pickAndClaim(modelName, coldLoadFootprintMiB, 0L);
    }

    /**
     * Phase D overload — also propagates this call's estimated KV-cache
     * footprint so the FitPredictor sees real in-flight KV pressure and
     * concurrent claims accumulate visibly. Passing 0 reproduces v2.2
     * model-weights-only behavior. See {@link KvCacheEstimator}.
     */
    public Optional<Pick> pickAndClaim(String modelName, long coldLoadFootprintMiB,
                                        long thisCallKvCacheMiB) {
        return pickAndClaim(modelName, coldLoadFootprintMiB, thisCallKvCacheMiB, 0L, Mode.ANY);
    }

    /**
     * Like {@link #pickAndClaim(String, long, long)}, restricted to servers whose
     * context for the model holds {@code promptTokens} ({@link ContextFit}).
     */
    public Optional<Pick> pickAndClaim(String modelName, long coldLoadFootprintMiB,
                                        long thisCallKvCacheMiB, long promptTokens) {
        return pickAndClaim(modelName, coldLoadFootprintMiB, thisCallKvCacheMiB, promptTokens, Mode.ANY);
    }

    /**
     * Like {@link #pickAndClaim(String, long, long)}, restricted to servers where
     * the model is already warm (resident or loading) and a slot is free: a claim
     * here costs no load and no eviction. Empty when no server has the model warm
     * with room.
     */
    public Optional<Pick> pickAndClaimWarm(String modelName, long coldLoadFootprintMiB,
                                           long thisCallKvCacheMiB) {
        return pickAndClaimWarm(modelName, coldLoadFootprintMiB, thisCallKvCacheMiB, 0L);
    }

    /** {@link #pickAndClaimWarm(String, long, long)} for a prompt of {@code promptTokens}. */
    public Optional<Pick> pickAndClaimWarm(String modelName, long coldLoadFootprintMiB,
                                           long thisCallKvCacheMiB, long promptTokens) {
        return pickAndClaim(modelName, coldLoadFootprintMiB, thisCallKvCacheMiB, promptTokens, Mode.WARM_FREE_SLOT);
    }

    /**
     * Like {@link #pickAndClaim(String, long, long)}, restricted to servers where an
     * in-flight call is loading the model right now: the caller converges on that
     * loading copy and queues there instead of loading a second copy elsewhere.
     */
    public Optional<Pick> pickAndClaimLoading(String modelName, long coldLoadFootprintMiB,
                                              long thisCallKvCacheMiB) {
        return pickAndClaimLoading(modelName, coldLoadFootprintMiB, thisCallKvCacheMiB, 0L);
    }

    /** {@link #pickAndClaimLoading(String, long, long)} for a prompt of {@code promptTokens}. */
    public Optional<Pick> pickAndClaimLoading(String modelName, long coldLoadFootprintMiB,
                                              long thisCallKvCacheMiB, long promptTokens) {
        return pickAndClaim(modelName, coldLoadFootprintMiB, thisCallKvCacheMiB, promptTokens, Mode.LOADING);
    }

    /**
     * Like {@link #pickAndClaim(String, long, long, long)}, restricted to placements
     * where the call starts without queueing and without loading a second copy: a
     * warm (resident or loading) copy with a free slot, verified after the claim as
     * in {@link #pickAndClaimWarm}, or a cold load onto free memory when no copy of
     * the model is resident or loading on any server. Empty when the only copies
     * have no slot left for this call, so the caller can try another model before
     * it queues.
     */
    public Optional<Pick> pickAndClaimRoom(String modelName, long coldLoadFootprintMiB,
                                           long thisCallKvCacheMiB, long promptTokens) {
        return pickAndClaim(modelName, coldLoadFootprintMiB, thisCallKvCacheMiB, promptTokens, Mode.ROOM);
    }

    /** Which ranked candidates a claim may use. */
    enum Mode {
        /** Every feasible candidate, by the weighted cost. */
        ANY,
        /** Warm (resident or loading) with a free slot. */
        WARM_FREE_SLOT,
        /** Being loaded by an in-flight call, not yet resident; joins whether or not a slot is free. */
        LOADING,
        /**
         * Starts without queueing: warm with a free slot, or cold when no copy of the
         * model is resident or loading anywhere ({@code copyExists} false).
         */
        ROOM,
        /**
         * Cold on the server: loads the model there even when a copy is resident on
         * another server, for a policy that chose this server as the soonest to
         * finish. Like every load it converges: a claim that finds a load of the same
         * model already started on any server releases its ticket.
         */
        COLD;

        boolean admits(Candidate c, String model, java.util.function.Function<ServerState, EngineDriver> drivers,
                       boolean copyExists) {
            return switch (this) {
                case ANY -> true;
                case WARM_FREE_SLOT -> c.warm() && drivers.apply(c.server()).hasFreeCapacity(c.server().forModel(model), c.activeCount());
                case LOADING -> c.warm() && !c.server().hasModelLoaded(model);
                case ROOM -> c.warm() ? drivers.apply(c.server()).hasFreeCapacity(c.server().forModel(model), c.activeCount())
                        : !copyExists;
                case COLD -> !c.warm();
            };
        }

        /** A warm claim admitted for a free slot re-counts the slots after its ticket is written. */
        boolean verifiesSlot(Candidate c) {
            return c.warm() && (this == WARM_FREE_SLOT || this == ROOM);
        }

        /** A cold claim admitted because no copy exists checks that no earlier claim started the load. */
        boolean verifiesLoad(Candidate c) {
            return !c.warm() && (this == ROOM || this == COLD);
        }
    }

    /**
     * True when at least one known server has enough usable VRAM to hold a model
     * of {@code footprintMiB}, ignoring what is resident or in flight now. False
     * means no GPU can ever hold it (the model is too large), as opposed to every
     * GPU being busy. Servers that have not published their VRAM total are
     * unknown and never prove the model too large, so an all-unknown list is true.
     * A server whose engine reserved its memory at start and hosts the model can
     * always hold it, whatever the model's size.
     */
    public static boolean canEverHold(List<ServerState> states, String model, long footprintMiB) {
        if (states != null && states.stream().anyMatch(p -> p.hostsWithoutMemoryBudget(model))) return true;
        return canEverHold(states, footprintMiB);
    }

    /** {@link #canEverHold(List, String, long)} for a model no engine-reserved server is known to host. */
    public static boolean canEverHold(List<ServerState> states, long footprintMiB) {
        if (states == null || states.isEmpty() || footprintMiB <= 0) return true;
        boolean anyKnown = false;
        for (ServerState p : states) {
            long usable = StaticFitPredictor.usableVramMiB(p.totalVramMiB());
            if (usable <= 0) continue;
            anyKnown = true;
            if (usable >= footprintMiB) return true;
        }
        return !anyKnown;
    }

    /** Warm (resident or loading) and the server can start another call now. */
    boolean warmWithFreeSlot(Candidate c) {
        return Mode.WARM_FREE_SLOT.admits(c, c.server().name(), this::driverFor, true);
    }

    /** A warm candidate whose copy another call plans to unload is not warm for this call. */
    private boolean plannedForEviction(Candidate c, String model) {
        return c.warm() && ticketManager.plannedEvictionsOn(c.server().name()).containsKey(model);
    }

    // ---- when no server has room: queue on a loaded copy, or unload idle models ----

    /**
     * The shortest expected wait for a slot on a loaded (or loading) copy of any of
     * {@code models}, from the in-flight calls on each server and its recent call
     * latency ({@link PlacementCostModel#expectedWaitSeconds}). Empty when no ready
     * server has any of them.
     */
    public Optional<PlacementCostModel.QueueOption> queueOption(List<String> models, List<ServerState> states) {
        return queueOption(models, states, 0L);
    }

    /** {@link #queueOption(List, List)} over copies whose context holds {@code promptTokens}. */
    public Optional<PlacementCostModel.QueueOption> queueOption(List<String> models, List<ServerState> states,
                                                               long promptTokens) {
        long now = System.currentTimeMillis();
        PlacementCostModel.QueueOption best = null;
        for (ServerState p : states) {
            if (!p.ready() || isCircuitOpen(p.name())) continue;
            for (String m : models) {
                if (queueable(p, m, promptTokens)) {
                    double wait = driverFor(p).expectedWaitSeconds(p.forModel(m), elapsedSeconds(p, now), callSeconds(p));
                    if (best == null || wait < best.waitSeconds()) {
                        best = new PlacementCostModel.QueueOption(m, p.name(), wait);
                    }
                }
            }
        }
        return Optional.ofNullable(best);
    }

    /** A call can queue for {@code model} on {@code p}: its context holds the prompt and a copy is loaded or loading. */
    private boolean queueable(ServerState p, String model, long promptTokens) {
        return ContextFit.holds(p, model, promptTokens)
                && (p.hasModelLoaded(model) || ticketManager.activeModelsOn(p.name()).contains(model));
    }

    private List<Double> elapsedSeconds(ServerState p, long nowMs) {
        return ticketManager.inFlightStartsFor(p.name()).stream()
                .map(t -> Math.max(0L, nowMs - t.toEpochMilli()) / 1000.0)
                .toList();
    }

    /** Recent observed call latency on the server, or the default when none was observed. */
    double callSeconds(ServerState p) {
        double ms = recentLatency.getOrDefault(p.latencyKey(), 0.0);
        return ms > 0 ? ms / 1000.0 : PlacementCostModel.DEFAULT_CALL_SECONDS;
    }

    /**
     * The cheapest plan to unload idle resident models so {@code model} (of
     * {@code footprintMiB}) fits, across ready servers whose usable VRAM can hold
     * it. Models with in-flight work, or already planned for unloading by another
     * call, are never chosen. Empty when no server can make room.
     */
    public Optional<PlacementCostModel.EvictionPlan> planEviction(String model, long footprintMiB,
                                                                 List<ServerState> states,
                                                                 java.util.Map<String, ModelDemand> demand) {
        return planEviction(model, footprintMiB, states, demand, 0L);
    }

    /** {@link #planEviction(String, long, List, java.util.Map)} on servers whose context holds {@code promptTokens}. */
    public Optional<PlacementCostModel.EvictionPlan> planEviction(String model, long footprintMiB,
                                                                 List<ServerState> states,
                                                                 java.util.Map<String, ModelDemand> demand,
                                                                 long promptTokens) {
        PlacementCostModel.EvictionPlan best = null;
        for (ServerState p : states) {
            if (!hasOrLoads(p, model, ticketManager.activeModelsOn(p.name()))
                    || !ContextFit.holds(p, model, promptTokens)) continue;
            PlacementCostModel.EvictionPlan plan = planOn(p, model, footprintMiB, demand);
            if (plan != null && (best == null || plan.costSeconds() < best.costSeconds())) {
                best = plan;
            }
        }
        return Optional.ofNullable(best);
    }

    private PlacementCostModel.EvictionPlan planOn(ServerState p, String model, long footprintMiB,
                                                    java.util.Map<String, ModelDemand> demand) {
        if (p.isFixed()) return null; // a fixed model is never evicted
        long usable = StaticFitPredictor.usableVramMiB(p.totalVramMiB());
        if (!p.engineFit().budgetsMemory() || !p.ready() || isCircuitOpen(p.name()) || usable < footprintMiB) return null;
        java.util.Map<String, Long> residents = new java.util.HashMap<>(
                p.loadedModelFootprintsMiB() == null ? java.util.Map.of() : p.loadedModelFootprintsMiB());
        ticketManager.residentFootprintsFor(p.name()).forEach((m, fp) -> residents.merge(m, fp, Math::max));
        java.util.Set<String> unavailable = new java.util.HashSet<>(ticketManager.activeModelsOn(p.name()));
        unavailable.addAll(ticketManager.plannedEvictionsOn(p.name()).keySet());
        unavailable.add(model);
        long free = usable - residents.values().stream().mapToLong(Long::longValue).sum()
                - ticketManager.activeFootprintFor(p.name());
        SwitchCostProfile profile = driver.costProfile();
        var victims = EvictionPlanner.chooseVictims(residents, unavailable, demand, free, footprintMiB);
        if (victims.isEmpty() || victims.get().isEmpty()) return null;
        return new PlacementCostModel.EvictionPlan(p.name(), victims.get(),
                PlacementCostModel.evictionCostSeconds(profile, footprintMiB, victims.get()));
    }

    /**
     * Claim the server in {@code plan} for a cold load of {@code model}, with the
     * planned evictions counted in the ticket budget (see
     * {@link TicketManager#claimWithEvictions}). The caller unloads the victims
     * after a successful claim, then makes the call.
     */
    public Optional<Pick> claimWithEvictions(String model, long footprintMiB, long kvMiB,
                                             PlacementCostModel.EvictionPlan plan, List<ServerState> states) {
        Optional<ServerState> server = states.stream().filter(p -> p.name().equals(plan.server())).findFirst();
        if (server.isEmpty()) return Optional.empty();
        java.util.Map<String, Long> evictions = new java.util.HashMap<>();
        plan.victims().forEach(v -> evictions.put(v.model(), v.footprintMiB()));
        ServerState p = server.get();
        return ticketManager.claimWithEvictions(p.name(), footprintMiB, kvMiB, p.engineFit().ticketHeadroomMiB(p), model,
                        evictions, p.loadedModels() == null ? java.util.Set.of() : new java.util.HashSet<>(p.loadedModels()))
                .map(t -> new Pick(p, t, FitScore.yes(0L, "cold load after unloading " + plan.victimModels())));
    }

    /** The lifecycle driver that loads and releases models on servers. */
    public EngineDriver driver() {
        return driver;
    }

    /**
     * The driver for one server, chosen by its engine: the Ollama driver for ollama (or a
     * state that names no engine), and a driver whose load and release do nothing for any
     * other engine, so Ollama's endpoints are never called on another engine's server.
     */
    public EngineDriver driverFor(ServerState server) {
        EngineDriver engineDriver = engineDriverFor(server);
        return server.isFixed() ? new FixedModelDriver(engineDriver) : engineDriver;
    }

    private EngineDriver engineDriverFor(ServerState server) {
        if (ChatEngines.isOllama(server.engine())) {
            return driver;
        }
        String engine = server.engine().trim().toLowerCase(java.util.Locale.ROOT);
        ModelLifecycle held = lifecycle.get();
        return noLifecycle.computeIfAbsent(engine, e -> held == null
                ? new OperatorLifecycleDriver(driver, e) : new OperatorLifecycleDriver(driver, e, held));
    }

    /** Drops the cached server-state snapshot so the next read is fresh. */
    public void invalidateCache() {
        cache.set(null);
    }

    private Optional<Pick> pickAndClaim(String modelName, long coldLoadFootprintMiB,
                                        long thisCallKvCacheMiB, long promptTokens, Mode mode) {
        return pickAndClaim(modelName, coldLoadFootprintMiB, thisCallKvCacheMiB, promptTokens, mode, null);
    }

    /** How a chosen server takes a call now: a free slot on a warm copy, or a cold load. */
    public enum Start { SLOT, LOAD }

    /**
     * Claims a call of {@code modelName} on the one server named, the way
     * {@code start} says, with the same checks as the other claims: a slot is
     * re-counted after the ticket is written, and concurrent cold loads on the
     * server converge on one. Empty when that server cannot take it that way now.
     */
    public Optional<Pick> pickAndClaimOn(String serverName, Start start, String modelName,
                                         long coldLoadFootprintMiB, long thisCallKvCacheMiB, long promptTokens) {
        Mode mode = switch (start) {
            case SLOT -> Mode.WARM_FREE_SLOT;
            case LOAD -> Mode.COLD;
        };
        return pickAndClaim(modelName, coldLoadFootprintMiB, thisCallKvCacheMiB, promptTokens, mode, serverName);
    }

    /**
     * One way a call of a model could run on a server: whether a copy is warm there
     * (resident or loading), whether the server has a slot free now, and the
     * expected wait for one when it has not (0 when it has).
     */
    public record Option(ServerState server, boolean warm, boolean freeSlot, double waitSeconds, int activeCalls) {
        /** An option on a server with no calls counted. */
        public Option(ServerState server, boolean warm, boolean freeSlot, double waitSeconds) {
            this(server, warm, freeSlot, waitSeconds, 0);
        }

        /** True when the call starts now: a free slot, on a warm copy or for a cold load. */
        public boolean startsNow() {
            return freeSlot;
        }
    }

    /**
     * Every server that could take a call of {@code modelName} now, as the claims
     * see it (fit, memory, tickets, context, circuit), without claiming anything.
     */
    public List<Option> options(String modelName, long coldLoadFootprintMiB, long thisCallKvCacheMiB,
                                long promptTokens) {
        if (coldLoadFootprintMiB <= 0) return List.of();
        List<ServerState> states = readState();
        if (states.isEmpty()) return List.of();
        List<Candidate> ranked = admitted(rankCandidates(states, modelName, coldLoadFootprintMiB, loadView(),
                fitPredictor != null ? fitPredictor : DEFAULT_PREDICTOR, Math.max(thisCallKvCacheMiB, 0L)),
                modelName, promptTokens, Mode.ANY).candidates();
        long now = System.currentTimeMillis();
        List<Option> out = new ArrayList<>(ranked.size());
        for (Candidate c : ranked) {
            EngineDriver engineDriver = driverFor(c.server());
            ServerState forModel = c.server().forModel(modelName);
            boolean free = engineDriver.hasFreeCapacity(forModel, c.activeCount());
            double wait = free ? 0.0
                    : engineDriver.expectedWaitSeconds(forModel, elapsedSeconds(c.server(), now), callSeconds(c.server()));
            out.add(new Option(c.server(), c.warm(), free, wait, c.activeCount()));
        }
        return out;
    }

    /**
     * The servers among {@code serving} where the model is not resident: a ticket
     * for it there is a load in progress, not a call on a resident copy. A cold load
     * yields only to an earlier load, so a model resident and busy on a slow
     * server never stops a load on a faster one.
     */
    private static Set<String> loading(Set<String> serving, List<ServerState> states, String model) {
        Set<String> resident = new java.util.HashSet<>();
        for (ServerState p : states) {
            if (p.hasModelLoaded(model)) resident.add(p.name());
        }
        Set<String> out = new java.util.HashSet<>(serving);
        out.removeAll(resident);
        return out;
    }

    /**
     * True when {@code p} can run {@code model}: it has the model, or a call holds a
     * ticket loading it there ({@code loading}, the models in flight on {@code p}).
     */
    static boolean hasOrLoads(ServerState p, String model, Set<String> loading) {
        return p.offers(model) && (p.hasModel(model) || (loading != null && loading.contains(model)));
    }

    /** The models calls hold tickets for on the server: loading or loaded. */
    public Set<String> activeModelsOn(String serverName) {
        return ticketManager.activeModelsOn(serverName);
    }

    /**
     * True when some ready server in {@code states} has one of {@code models} or is
     * loading it; {@code loadingOn} gives the models in flight on a server.
     */
    public static boolean someServerHasAny(List<ServerState> states, List<String> models,
                                             java.util.function.Function<String, Set<String>> loadingOn) {
        for (ServerState p : states) {
            if (!p.ready()) continue;
            Set<String> loading = loadingOn.apply(p.name());
            for (String m : models) {
                if (hasOrLoads(p, m, loading)) return true;
            }
        }
        return false;
    }

    /** What the ranking reads about load on each server: tickets, latency, circuit, residency. */
    private LoadView loadView() {
        return LoadView.of(
                        p -> ticketManager.activeCountFor(p.name()),
                        p -> ticketManager.activeFootprintFor(p.name()),
                        p -> recentLatency.getOrDefault(p.latencyKey(), 0.0),
                        this::isCircuitOpen)
                .withKvCache(p -> ticketManager.activeKvCacheFor(p.name()))
                .withActiveModels(p -> ticketManager.activeModelsOn(p.name()))       // cold-start convergence
                .withResidentOverlay(p -> ticketManager.residentFootprintsFor(p.name())); // residency overlay (anti-thrash)
    }

    /** {@link #pickAndClaim(String, long, long, long, Mode)} limited to {@code onlyServer} when it is set. */
    private Optional<Pick> pickAndClaim(String modelName, long coldLoadFootprintMiB,
                                        long thisCallKvCacheMiB, long promptTokens, Mode mode, String onlyServer) {
        if (coldLoadFootprintMiB <= 0) return Optional.empty();
        if (thisCallKvCacheMiB < 0) thisCallKvCacheMiB = 0L;
        final long kvForThisCall = thisCallKvCacheMiB;

        for (int attempt = 0; attempt < PICK_RETRY_BUDGET; attempt++) {
            List<ServerState> states = readState();
            if (states.isEmpty()) return Optional.empty();

            Admission admission = candidatesFor(states, modelName, coldLoadFootprintMiB, kvForThisCall,
                    promptTokens, mode, onlyServer);
            if (admission.candidates().isEmpty()) {
                log.debug("No candidate fits for model {} (attempt {}): saturated or no headroom incl. KV {} MiB",
                        modelName, attempt + 1, kvForThisCall);
                return Optional.empty();
            }

            Optional<Pick> pick = claimFirstAvailable(admission.candidates(),
                    new Claim(modelName, coldLoadFootprintMiB, kvForThisCall, mode, admission.serving()), attempt);
            if (pick.isPresent()) return pick;
            cache.set(null);
        }
        log.debug("pickAndClaim exhausted {} attempts for model {}", PICK_RETRY_BUDGET, modelName);
        return Optional.empty();
    }

    /**
     * The candidates a mode admits, and the servers that could serve this call
     * whatever the mode (where a copy of the model would count for convergence).
     */
    private record Admission(List<Candidate> candidates, Set<String> serving) {}

    /**
     * The ranked candidates for one claim attempt: those {@code mode} admits, only on
     * {@code onlyServer} when it is set, and the servers a cold claim must check
     * for an earlier load ({@link Mode#COLD}: only where the model is not resident).
     */
    private Admission candidatesFor(List<ServerState> states, String modelName, long footprintMiB, long kvMiB,
                                    long promptTokens, Mode mode, String onlyServer) {
        Admission admission = admitted(rankCandidates(states, modelName, footprintMiB, loadView(),
                fitPredictor != null ? fitPredictor : DEFAULT_PREDICTOR, kvMiB), modelName, promptTokens, mode);
        List<Candidate> ranked = onlyServer == null ? admission.candidates()
                : admission.candidates().stream().filter(c -> c.server().name().equals(onlyServer)).toList();
        Set<String> serving = mode == Mode.COLD ? loading(admission.serving(), states, modelName) : admission.serving();
        return new Admission(ranked, serving);
    }

    /**
     * The ranked candidates {@code mode} admits. A copy counts only where it can
     * serve this call: not planned for unloading, and with a context that holds the
     * prompt, so a copy this call cannot use never stops a load elsewhere.
     */
    private Admission admitted(List<Candidate> ranked, String modelName, long promptTokens, Mode mode) {
        List<Candidate> usable = ranked.stream()
                .filter(c -> !plannedForEviction(c, modelName)
                        && ContextFit.holds(c.server(), modelName, promptTokens))
                .toList();
        boolean copyExists = usable.stream().anyMatch(Candidate::warm);
        java.util.Set<String> serving = new java.util.HashSet<>();
        usable.forEach(c -> serving.add(c.server().name()));
        return new Admission(usable.stream().filter(c -> mode.admits(c, modelName, this::driverFor, copyExists)).toList(),
                serving);
    }

    /**
     * Walk the ranked candidates best-first and return the first one whose
     * ticket claim succeeds, or {@link Optional#empty()} if every candidate
     * loses the race to a concurrent claim.
     */
    private Optional<Pick> claimFirstAvailable(List<Candidate> ranked, Claim request, int attempt) {
        String modelName = request.model();
        long kvForThisCall = request.kvMiB();
        for (Candidate c : ranked) {
            long claimFootprint = c.warm() ? WARM_SCRATCH_MIB : request.footprintMiB();
            Optional<Ticket> ticket = claimOn(c, new Claim(modelName, claimFootprint, kvForThisCall, request.mode(),
                    request.serving()));
            if (ticket.isPresent() && leftWarmSinceRanked(c, modelName)) {
                log.debug("Releasing the ticket on {}: {} stopped being awake after it was ranked", c.server().name(),
                        modelName);
                ticketManager.release(ticket.get());
                continue;
            }
            if (ticket.isPresent()) {
                log.debug("JIT pick: server={} model={} warm={} claim={}MiB kv={}MiB slots={}/{} (attempt={})",
                        c.server().name(), modelName, c.warm(), claimFootprint, kvForThisCall,
                        c.activeCount() + 1, c.server().maxParallel(), attempt + 1);
                // queued: joined a warm (resident or loading) copy without a verified slot.
                return Optional.of(new Pick(c.server(), ticket.get(), c.score(),
                        c.warm() && !request.mode().verifiesSlot(c)));
            }
        }
        return Optional.empty();
    }

    /**
     * True when the server's state the candidate was ranked on showed the model awake and the
     * state, read afresh after the ticket was claimed, no longer does: the operator started
     * draining it, or it went to sleep. A candidate ranked warm only because another call's
     * ticket is waking the model reads not awake in both states and stays claimed, so a
     * second call can join the copy the first is waking. An engine that keeps models asleep (vLLM) counts the tickets
     * on a draining model's server before it puts the model to sleep, so the order is total:
     * a ticket claimed before the operator's read is counted and holds the switch, and one
     * claimed after it reads the draining state here, is released, and the call is placed
     * again (a call placed on the model once it reads as not awake waits for the switch
     * through the operator). Engines that budget memory never drain. A state that cannot be
     * read after the claim fails open: the ticket stays, and if the operator's drain had
     * already listed the tickets the call can be cut off by the switch.
     */
    private boolean leftWarmSinceRanked(Candidate c, String modelName) {
        if (!c.server().hasModelLoaded(modelName) || c.server().engineFit().budgetsMemory()) return false;
        cache.set(null);
        return readState().stream()
                .filter(p -> p.name().equals(c.server().name()))
                .findFirst()
                .map(p -> p.isDraining(modelName) || !p.hasModelLoaded(modelName))
                .orElse(false);
    }

    /**
     * What one claim asks for: the model, the footprint (the cold-load footprint for
     * a request, the ticket's own footprint on a candidate) and KV estimate,
     * the mode that admitted the candidate, and the servers whose copy of the
     * model could serve this call, before the mode's filter.
     */
    private record Claim(String model, long footprintMiB, long kvMiB, Mode mode, java.util.Set<String> serving) {}

    /**
     * Claims a ticket on the candidate. The ticket carries the model name so other
     * selectors arriving during this call's cold load see the in-flight load and
     * converge here (see [[Cold-Start Model-Load Wedge]]). A warm claim that was
     * admitted for a free slot ({@link Mode#WARM_FREE_SLOT}, {@link Mode#ROOM})
     * re-checks the slot after the ticket is written, so concurrent claimers that
     * read the same free slot do not all keep it: the losers release and move on to
     * the next candidate. This holds for a copy that is still loading as well as a
     * resident one. A cold claim admitted because no copy exists ({@link Mode#ROOM})
     * re-checks that no earlier claim started the same load, so concurrent first
     * loads leave one load, and the losers retry and join it.
     */
    private Optional<Ticket> claimOn(Candidate c, Claim claim) {
        String server = c.server().name();
        long headroomBudget = c.server().engineFit().ticketHeadroomMiB(c.server());
        if (claim.mode().verifiesSlot(c)) {
            return ticketManager.claimSlot(server, claim.footprintMiB(), claim.kvMiB(), headroomBudget,
                    claim.model(), ahead -> driverFor(c.server()).hasFreeCapacity(c.server().forModel(claim.model()), ahead));
        }
        if (claim.mode().verifiesLoad(c)) {
            return ticketManager.claimLoad(server, claim.footprintMiB(), claim.kvMiB(), headroomBudget,
                    claim.model(), claim.serving());
        }
        return ticketManager.claim(server, claim.footprintMiB(), claim.kvMiB(), headroomBudget, claim.model());
    }

    /** Max retries when every ranked candidate loses the race to concurrent claims. */
    static final int PICK_RETRY_BUDGET = 5;

    /**
     * Merge operator-published per-model resident footprints with the residency
     * overlay, taking the per-model MAX so a just-loaded model recorded in the
     * overlay is counted immediately, without double-counting one the probe has
     * already published. Returns the summed resident footprint in MiB. Either map
     * may be null/empty.
     */
    static long mergedResidentMiB(java.util.Map<String, Long> published,
                                  java.util.Map<String, Long> overlay) {
        java.util.Map<String, Long> pub = published == null ? java.util.Map.of() : published;
        java.util.Map<String, Long> ov = overlay == null ? java.util.Map.of() : overlay;
        if (pub.isEmpty() && ov.isEmpty()) return 0L;
        java.util.Set<String> models = new java.util.HashSet<>(pub.keySet());
        models.addAll(ov.keySet());
        long total = 0L;
        for (String m : models) {
            long a = pub.getOrDefault(m, 0L);
            long b = ov.getOrDefault(m, 0L);
            total += Math.max(a, b);
        }
        return total;
    }

    /**
     * The footprint a ticket records for a call that joins a model already warm
     * (resident or loading) on the server. It marks the call's slot; it is not
     * memory per call. The engines Kubemoot drives reserve a model's memory when
     * they load it (Ollama's KV slab, vLLM's preallocated KV pool), so the ticket
     * budget counts each model once per server at its largest ticket
     * ({@code TicketManager.distinctFootprintMiB}): any number of warm calls of one
     * model hold this amount once, and a cold load of that model adds only what it
     * exceeds it by.
     */
    static final long WARM_SCRATCH_MIB = 512;

    /**
     * Candidate server with the warm/cold and concurrency metadata
     * needed by {@link #pickAndClaim} to issue the right claim shape.
     * Internal carrier for {@link #rankCandidates}.
     */
    record Candidate(ServerState server, boolean warm, int activeCount, double latency, FitScore score) {}

    /**
     * The live scheduling state {@link #rankCandidates} reads per server. Built
     * with {@link #of} for the required accessors; the optional ones (in-flight
     * KV reservations, models being cold-loaded, residency overlay) are added
     * with the {@code with} methods and default when null.
     */
    record LoadView(
            java.util.function.ToIntFunction<ServerState> activeCount,
            java.util.function.ToLongFunction<ServerState> activeFootprint,
            java.util.function.ToDoubleFunction<ServerState> observedLatency,
            java.util.function.Predicate<String> isCircuitOpen,
            java.util.function.ToLongFunction<ServerState> activeKvCache,
            java.util.function.Function<ServerState, java.util.Set<String>> activeModels,
            java.util.function.Function<ServerState, java.util.Map<String, Long>> residentOverlay) {

        static LoadView of(java.util.function.ToIntFunction<ServerState> activeCount,
                           java.util.function.ToLongFunction<ServerState> activeFootprint,
                           java.util.function.ToDoubleFunction<ServerState> observedLatency,
                           java.util.function.Predicate<String> isCircuitOpen) {
            return new LoadView(activeCount, activeFootprint, observedLatency, isCircuitOpen, null, null, null);
        }

        LoadView withKvCache(java.util.function.ToLongFunction<ServerState> fn) {
            return new LoadView(activeCount, activeFootprint, observedLatency, isCircuitOpen, fn, activeModels,
                    residentOverlay);
        }

        LoadView withActiveModels(java.util.function.Function<ServerState, java.util.Set<String>> fn) {
            return new LoadView(activeCount, activeFootprint, observedLatency, isCircuitOpen, activeKvCache, fn,
                    residentOverlay);
        }

        LoadView withResidentOverlay(java.util.function.Function<ServerState, java.util.Map<String, Long>> fn) {
            return new LoadView(activeCount, activeFootprint, observedLatency, isCircuitOpen, activeKvCache,
                    activeModels, fn);
        }
    }

    /**
     * The per-server state accessors {@link #buildFits} reads while evaluating
     * each server's fit. Bundled into one carrier so the fit loop takes a single
     * parameter instead of five separate function arguments. A null field is
     * tolerated and defaulted inside {@code buildFits}, exactly as the prior
     * per-argument null guards did — behaviour is unchanged.
     */
    record FitAccessors(
            java.util.function.ToIntFunction<ServerState> activeCount,
            java.util.function.ToDoubleFunction<ServerState> observedLatency,
            java.util.function.Predicate<String> isCircuitOpen,
            java.util.function.ToLongFunction<ServerState> activeKvCache,
            java.util.function.Function<ServerState, java.util.Set<String>> activeModels) {}

    /**
     * Pure selection-ranking helper for {@link #pickAndClaim}, package-private
     * for unit testing. Filters to ready servers that pass the right gate
     * (slot count for warm, VRAM headroom for cold-load), sorts best-fit
     * first, returns the ordered candidate list.
     *
     * Gates:
     * <ul>
     *   <li><b>Warm</b> (model loaded on server): pass when
     *       {@code activeTicketCount < maxParallel}. Slot semantics —
     *       concurrent calls share the loaded weights.</li>
     *   <li><b>Cold</b> (model not loaded on server): pass when
     *       {@code preTicketHeadroom − activeFootprint ≥ coldLoadFootprint}.
     *       Cold-load needs the full model size of free VRAM.</li>
     * </ul>
     *
     * Ranking (lowest score wins):
     * <ol>
     *   <li><b>Primary:</b> {@code activeCount / maxParallel} ascending —
     *       fewest in-flight-per-slot wins. Bin-pack-spread: the second
     *       caller sees the first's ticket and naturally picks the other
     *       server. Emergent balance without static heuristics.</li>
     *   <li><b>Tiebreak 1:</b> warm beats cold at equal saturation —
     *       avoid the cold-load latency tax.</li>
     *   <li><b>Tiebreak 2:</b> lower self-observed latency wins —
     *       a server that just took 30s gets bumped down even at
     *       equal saturation. Self-correcting against false-warm cases.</li>
     * </ol>
     */
    static List<Candidate> rankCandidates(
            List<ServerState> states,
            String modelName,
            long coldLoadFootprintMiB,
            LoadView load,
            FitPredictor predictor) {
        return rankCandidates(states, modelName, coldLoadFootprintMiB, load, predictor, 0L);
    }

    /**
     * Also threads {@code thisCallKvCacheMiB} (this call's estimated KV-cache
     * need) into {@link FitInputs} so the predictor's cold-load gate factors in
     * real KV-cache VRAM pressure, together with the in-flight KV reservations,
     * the models servers are cold-loading (so a second selector converges on
     * the loading server instead of cold-loading elsewhere; see
     * [[Cold-Start Model-Load Wedge]]) and the residency overlay.
     */
    static List<Candidate> rankCandidates(
            List<ServerState> states,
            String modelName,
            long coldLoadFootprintMiB,
            LoadView load,
            FitPredictor predictor,
            long thisCallKvCacheMiB) {
        if (states == null || coldLoadFootprintMiB <= 0) return List.of();
        java.util.function.Function<ServerState, java.util.Map<String, Long>> overlayFn =
                load.residentOverlay() == null ? p -> java.util.Map.of() : load.residentOverlay();
        java.util.function.ToLongFunction<ServerState> activeFootprintFn = load.activeFootprint();

        List<Candidate> fits = buildFits(
                states, modelName, coldLoadFootprintMiB, predictor, thisCallKvCacheMiB,
                new FitAccessors(load.activeCount(), load.observedLatency(), load.isCircuitOpen(),
                        load.activeKvCache(), load.activeModels()));
        if (fits.isEmpty()) return List.of();

        // Weighted-cost placement (lower is better; pick argmin). No tiers - warm,
        // cold-onto-free, and cold-with-eviction are regions that fall out of the
        // summed weights. See [[JIT Scheduler Locality Algorithm]].
        //   contention           in-flight calls competing for this GPU's slots
        //   + reliabilityPenalty learned success-rate (v2 LearningFitPredictor)
        //   + loadCost           0 if warm (already resident); a model load otherwise
        //   + evictCost          0 if warm or cold-onto-free; large if a load must
        //                        evict resident models; near-forbidden if it would
        //                        evict a card with in-flight (live) work
        fits.sort(Comparator
                .<Candidate>comparingDouble(c -> placementCost(c, modelName, coldLoadFootprintMiB, activeFootprintFn, overlayFn))
                .thenComparingDouble(Candidate::latency));
        return fits;
    }

    /**
     * Build the feasible-candidate list for {@link #rankCandidates}: for each
     * server that has the model or is loading it, evaluate the {@link FitPredictor}
     * gate and keep only those that {@code canServe}. Pure extraction of the per-server fit loop; behaviour
     * and ordering are identical to the inline form.
     */
    private static List<Candidate> buildFits(
            List<ServerState> states,
            String modelName,
            long coldLoadFootprintMiB,
            FitPredictor predictor,
            long thisCallKvCacheMiB,
            FitAccessors accessors) {
        java.util.function.Predicate<String> circuitOpen =
                accessors.isCircuitOpen() == null ? n -> false : accessors.isCircuitOpen();
        FitPredictor fit = (predictor == null) ? DEFAULT_PREDICTOR : predictor;
        java.util.function.ToLongFunction<ServerState> kvSum =
                accessors.activeKvCache() == null ? p -> 0L : accessors.activeKvCache();
        java.util.function.Function<ServerState, java.util.Set<String>> modelsFn =
                accessors.activeModels() == null ? p -> java.util.Set.of() : accessors.activeModels();

        List<Candidate> fits = new ArrayList<>();
        for (ServerState p : states) {
            if (!hasOrLoads(p, modelName, modelsFn.apply(p))) continue;
            int active = accessors.activeCount().applyAsInt(p);
            double latency = accessors.observedLatency().applyAsDouble(p);
            FitInputs inputs = new FitInputs(
                    p, modelName,
                    active,
                    kvSum.applyAsLong(p),               // Phase D: actual in-flight KV reservations
                    coldLoadFootprintMiB,
                    thisCallKvCacheMiB,                  // Phase D: this call's KV estimate
                    latency,
                    circuitOpen.test(p.name()),
                    modelsFn.apply(p));                  // in-flight cold-loads
            FitScore score = fit.predict(inputs);
            if (!score.canServe()) continue;
            // warm = truly-warm OR an active ticket is loading this model
            // (in-flight cold-load that this selector should converge on).
            boolean warm = inputs.modelWarmOrLoading();
            fits.add(new Candidate(p, warm, active, latency, score));
        }
        return fits;
    }

    /**
     * Weighted placement cost for a single candidate (lower is better). Pure
     * extraction of the {@link #rankCandidates} sort comparator's primary key;
     * the summed terms and their weights are unchanged.
     */
    private static double placementCost(
            Candidate c,
            String modelName,
            long coldLoadFootprintMiB,
            java.util.function.ToLongFunction<ServerState> activeFootprintFn,
            java.util.function.Function<ServerState, java.util.Map<String, Long>> overlayFn) {
        ServerState p = c.server();
        if (!p.engineFit().budgetsMemory()) {
            return servedModelCost(c, modelName);
        }
        long usable = StaticFitPredictor.usableVramMiB(p.totalVramMiB());
        // Everything that takes up room, freshest-first:
        //   resident = per-model MAX(operator-published /api/ps, residency
        //              overlay). The overlay is recorded the instant a model
        //              runs on a server, so a just-loaded model is visible
        //              here without waiting for the ~30s probe - the fix for
        //              the 2026-06-11 thrash where a stale-free 5090 let 8B
        //              cold-load onto the resident 32B. MAX (not sum) avoids
        //              double-counting a model the probe already published.
        //   inFlight = in-flight per-call ticket claims (a concurrent load
        //              not yet resident).
        long resident = mergedResidentMiB(p.loadedModelFootprintsMiB(), overlayFn.apply(p));
        long publishedResident = p.loadedFootprintSumMiB();
        long inFlight = activeFootprintFn == null ? 0L : activeFootprintFn.applyAsLong(p);
        long free = Math.max(0L, usable - resident - inFlight);
        // Best-fit (best-fit-decreasing bin-packing): prefer the card
        // whose usable VRAM most tightly fits this model, so a big GPU
        // is reserved for a big model instead of being squatted by a
        // small one. Without this, a small model happily takes a big
        // card's free room (more free = looks attractive), then a model
        // that ONLY fits the big card has to evict it - the 2026-06-11
        // thrash. excess/occupancy is dimensionless so it scales across
        // GPU sizes; applies warm AND cold so a model warm on a too-big
        // card is nudged back toward its right-sized home.
        double bestFit = coldLoadFootprintMiB > 0
                ? BEST_FIT_WEIGHT * Math.max(0L, usable - coldLoadFootprintMiB)
                        / coldLoadFootprintMiB
                : 0.0;
        double contention = p.engineFit().contention(p, c.activeCount());
        double reliabilityPenalty = (1.0 - c.score().successProbability())
                * RELIABILITY_PENALTY_WEIGHT;
        // Spill weight: a card whose resident set already exceeds usable
        // VRAM is running partly on CPU - glacial. Weight it heavily so a
        // healthy card wins even if busier; feasibility still keeps the
        // spilling card as a last-resort fallback (it is not excluded).
        double spillCost = (usable > 0 && publishedResident > usable) ? SPILL_PENALTY : 0.0;
        double loadCost = c.warm() ? 0.0 : COLD_LOAD_PENALTY;
        double evictCost = c.warm() ? 0.0 : evictionCost(c, coldLoadFootprintMiB, free);
        return contention + reliabilityPenalty + spillCost + loadCost + evictCost + bestFit;
    }

    /**
     * Placement cost of a candidate on an engine that reserved its memory at start:
     * the engine's own crowding, the learned reliability, and the wake a hosted but
     * asleep model costs. No memory term applies, because no load fits or evicts
     * anything: there is no best-fit, spill, or eviction cost.
     */
    private static double servedModelCost(Candidate c, String modelName) {
        ServerState p = c.server();
        double reliabilityPenalty = (1.0 - c.score().successProbability()) * RELIABILITY_PENALTY_WEIGHT;
        return p.engineFit().contention(p, c.activeCount()) + reliabilityPenalty
                + (c.warm() ? 0.0 : wakeCost(p, modelName));
    }

    /**
     * What waking a hosted but asleep model costs, in the units of {@link #COLD_LOAD_PENALTY}
     * (queued calls): the wake time the operator last observed for it, over a typical call,
     * else the load penalty when no wake has been observed.
     */
    static double wakeCost(ServerState p, String modelName) {
        return p.switchSeconds(modelName)
                .map(seconds -> seconds / PlacementCostModel.DEFAULT_CALL_SECONDS)
                .orElse(COLD_LOAD_PENALTY);
    }

    /**
     * Eviction-cost term for a COLD candidate. Zero when the cold load fits free
     * VRAM; {@link #EVICTION_LIVE_PENALTY} when the card has in-flight work that
     * a load would disrupt; otherwise a scaled {@link #EVICTION_IDLE_BASE}. Pure
     * extraction of the inline cold-eviction branch; values are unchanged.
     */
    private static double evictionCost(Candidate c, long coldLoadFootprintMiB, long free) {
        if (coldLoadFootprintMiB <= free) {
            return 0.0;
        }
        if (c.activeCount() > 0) {
            // The card has in-flight work; loading here evicts a
            // LIVE model and forces its reload. Near-forbidden -
            // this is the term that stops the 2026-06-11 thrash
            // (8B migrating onto the 32B-busy 5090).
            return EVICTION_LIVE_PENALTY;
        }
        // Idle resident models: eviction allowed but costly
        // (victims reload later). Scale by how much must go.
        double evictFrac = Math.min(1.0,
                (coldLoadFootprintMiB - free)
                        / (double) Math.max(coldLoadFootprintMiB, 1L));
        return EVICTION_IDLE_BASE * (1.0 + evictFrac);
    }

    /**
     * Load-cost weight for a cold candidate (model not resident, no in-flight
     * load). A model load is roughly several queued calls of wall-clock time, so
     * 5.0 means "cold and idle" only beats a warm card once that warm card has
     * ~5 calls queued ahead - locality wins by cost, not by rule. Applies to any
     * cold load (onto free room or with eviction). See [[JIT Scheduler Locality Algorithm]].
     */
    static final double COLD_LOAD_PENALTY = 5.0;

    /**
     * Penalty for a card whose resident set already exceeds usable VRAM - it is
     * spilling to CPU and serves glacially. 20.0 keeps a spilling card below any
     * healthy alternative (even a cold load, weight 5) while leaving it feasible
     * as a last resort. See [[JIT Scheduler Locality Algorithm]].
     */
    static final double SPILL_PENALTY = 20.0;

    /**
     * Best-fit weight. Scales {@code excess/occupancy} (how much bigger the card
     * is than the model needs) into the cost, so a model prefers the SMALLEST card
     * that fits it. Reserves big GPUs for big models and stops a small model from
     * squatting a big card's free room (then being evicted by a model that only
     * fits there).
     *
     * <p>Sized to DOMINATE contention, deliberately. Queueing on the right-fit card
     * must always beat migrating to a wrong-fit card, because migration costs a
     * full model load PLUS a future eviction while queueing is only wait;
     * contention should only break ties among equally-good-fit cards, never push a
     * model off the card it belongs on. With {@code num_parallel=1} a server's
     * contention climbs to ~the subcommittee size (8-15) under fan-out, so the
     * best-fit GAP between two cards must exceed that. At 25.0 the 5090-vs-4090 gap
     * for an 8B is ~30 (= 25 x (excess5090 - excess4090)/occupancy), comfortably
     * above any realistic fan-out (a weaker 8.0 gave a ~9.5 gap that a burst beat,
     * 2026-06-11). Still far below {@code EVICTION_LIVE_PENALTY}, so safety wins.
     * The standard best-fit-decreasing heuristic; scales to N heterogeneous GPUs.
     * See [[JIT Scheduler Locality Algorithm]].
     */
    static final double BEST_FIT_WEIGHT = 25.0;

    /**
     * Eviction-cost weight when a cold load must evict IDLE resident models to
     * fit (no in-flight work on the card). Eviction is expensive: the victims
     * reload later. 50.0 (×(1+evictFrac)) keeps it far above any realistic
     * contention or load weight, so evicting an idle card is chosen only when
     * every warm/cold-onto-free option is dramatically worse. See [[JIT Scheduler Locality Algorithm]].
     */
    static final double EVICTION_IDLE_BASE = 50.0;

    /**
     * Eviction-cost weight when a cold load would evict a card that has IN-FLIGHT
     * (live) work - disrupting running calls and forcing their reload. Near-
     * forbidden: 1000.0 dwarfs every other term, so a live card is evicted only
     * as an absolute last resort when nothing else can serve M. This is the term
     * that stops the 2026-06-11 thrash (8B migrating onto the 32B-busy 5090).
     */
    static final double EVICTION_LIVE_PENALTY = 1000.0;

    /**
     * Weight applied to learned reliability in the composite ranking
     * score. {@code (1 - SR) × WEIGHT} is added to the saturation
     * ratio. 0.5 means a 0% SR server scores 0.5 worse than a 100%
     * SR server at the same load — comparable to one extra ticket
     * on a maxParallel=2 server.
     */
    static final double RELIABILITY_PENALTY_WEIGHT = 0.5;

    /**
     * Ranking score for selection — LOWER is better (so min wins).
     * Combines state-reported saturation with self-observed latency:
     * {@code saturationRatio + (recentLatencyMs/1000 * LATENCY_PENALTY_PER_SECOND)}.
     * A 30s observed latency adds 3.0 to the score, equivalent to a
     * server with 3 agents already queued.
     */
    double scoreForRanking(ServerState state) {
        double latencyMs = recentLatency.getOrDefault(state.latencyKey(), 0.0);
        double latencyPenalty = (latencyMs / 1000.0) * LATENCY_PENALTY_PER_SECOND;
        return state.saturationRatio() + latencyPenalty;
    }

    /**
     * Record a failed inference call against the named server. After
     * {@link #CIRCUIT_FAILURE_THRESHOLD} failures within
     * {@link #CIRCUIT_FAILURE_WINDOW}, the circuit opens for
     * {@link #CIRCUIT_COOLDOWN} — the server is excluded from
     * {@link #rankCandidates} entirely during that window.
     *
     * Caller is {@code ChatService}'s finally block — fire on any path
     * that didn't produce a usable response (timeout, 5xx, exception,
     * ToolCallFailure with infrastructure cause). Don't fire for
     * application-level signals like stand_aside.
     */
    public void recordFailure(String server) {
        if (server == null || server.isEmpty()) return;
        Instant now = Instant.now();
        java.util.ArrayDeque<Instant> window = recentFailures.computeIfAbsent(
                server, k -> new java.util.ArrayDeque<>());
        synchronized (window) {
            // Trim out-of-window entries first.
            Instant cutoff = now.minus(CIRCUIT_FAILURE_WINDOW);
            while (!window.isEmpty() && window.peekFirst().isBefore(cutoff)) {
                window.pollFirst();
            }
            window.addLast(now);
            if (window.size() >= CIRCUIT_FAILURE_THRESHOLD) {
                openedAt.put(server, now);
                log.warn("Circuit OPEN for server {} after {} failures in {}s; excluding for {}s",
                        server, window.size(), CIRCUIT_FAILURE_WINDOW.toSeconds(),
                        CIRCUIT_COOLDOWN.toSeconds());
            }
        }
    }

    /**
     * Record a successful inference call. Closes the circuit (clears the
     * open timestamp + the failure window) so a recovered server can
     * be picked again immediately. Called by the half-open probe path:
     * if the server was open, the next pick that lands there is the
     * probe; success returns it to normal rotation.
     */
    public void recordSuccess(String server) {
        if (server == null || server.isEmpty()) return;
        if (openedAt.remove(server) != null) {
            log.info("Circuit CLOSED for server {} after successful probe", server);
        }
        java.util.ArrayDeque<Instant> window = recentFailures.get(server);
        if (window != null) {
            synchronized (window) { window.clear(); }
        }
    }

    /**
     * Returns true if the named server's circuit is currently open
     * (excluded from selection). False after the cooldown elapses, at
     * which point the server becomes pickable again as a half-open
     * probe candidate.
     */
    public boolean isCircuitOpen(String server) {
        if (server == null || server.isEmpty()) return false;
        Instant ot = openedAt.get(server);
        if (ot == null) return false;
        // Open only while still inside the cooldown window. Once the cooldown has
        // elapsed the open record is left in place (recordSuccess clears it on the
        // next successful probe), so a still-broken server re-opens immediately
        // on the next failure - the failure window is intentionally not cleared
        // until success.
        return !Instant.now().isAfter(ot.plus(CIRCUIT_COOLDOWN));
    }

    /** Test-only accessor for the per-server failure window. */
    java.util.Deque<Instant> failureWindowForTest(String server) {
        return recentFailures.get(server);
    }

    /** Test-only accessor for the per-server open-at timestamp. */
    Instant openedAtForTest(String server) {
        return openedAt.get(server);
    }

    /**
     * Feed an inference-call outcome to the injected {@link FitPredictor}
     * so it can learn per-(server, model) success rate and latency.
     * Called by ChatService's finally block alongside the existing
     * {@link #recordSuccess}/{@link #recordFailure} circuit-breaker hooks.
     * No-op when no predictor is injected or when the call had no
     * resolved server (static-fallback path).
     */
    public void recordOutcome(String server, String modelName, long latencyMs, boolean success) {
        FitPredictor fp = (fitPredictor == null) ? DEFAULT_PREDICTOR : fitPredictor;
        fp.recordOutcome(server, modelName, latencyMs, success);
    }

    /**
     * A finished call: its latency on {@code server}, the circuit breaker (a wedged server is
     * excluded from future picks for a cooldown), and, when {@code model} is not null, the
     * per-(server, model) outcome history that ranking weighs.
     */
    public void recordCallOutcome(String server, String model, long durationMs, boolean ok) {
        recordObservedLatencyFor(server, durationMs);
        if (ok) {
            recordSuccess(server);
        } else {
            recordFailure(server);
        }
        if (model != null) {
            recordOutcome(server, model, durationMs, ok);
            keepFixedModelResident(server, model);
        }
    }

    /**
     * After a call on a server that serves a fixed model, asks its engine to keep the model
     * resident: Ollama's chat API resets the model's expiry to the server's default on every
     * call, so it is set back to never.
     */
    private void keepFixedModelResident(String server, String model) {
        readState().stream()
                .filter(p -> p.name().equals(server) && p.isFixed() && p.offers(model))
                .findFirst()
                .ifPresent(p -> driverFor(p).keepResident(p, model));
    }

    /**
     * Record the observed end-to-end latency for an inference call against
     * a server endpoint. Called by ChatService after each successful
     * call. EMA-smoothed so a single outlier doesn't dominate ranking.
     *
     * Used by the next ranking: if observed latency for
     * endpoint X is significantly higher than peers (e.g., X cold-loaded
     * a 32B model while peers were already warm), X gets penalised and
     * subsequent picks prefer alternatives — even when MP state still
     * claims X is warm. Self-correcting against state staleness.
     */
    public void recordObservedLatencyFor(String serverName, long latencyMs) {
        readState().stream()
                .filter(p -> p.name().equals(serverName))
                .findFirst()
                .ifPresent(p -> recordObservedLatency(p.latencyKey(), latencyMs));
    }

    public void recordObservedLatency(String endpoint, long latencyMs) {
        if (endpoint == null || endpoint.isEmpty() || latencyMs <= 0) return;
        recentLatency.merge(endpoint, (double) latencyMs,
                (prev, sample) -> prev * (1.0 - LATENCY_EMA_ALPHA) + sample * LATENCY_EMA_ALPHA);
        log.debug("Observed latency for {}: {}ms (EMA now {}ms)",
                endpoint, latencyMs, recentLatency.get(endpoint));
    }

    /** Test-only accessor for the latency map. */
    java.util.Map<String, Double> latencyMapForTest() {
        return recentLatency;
    }

    /**
     * Read all server state snapshots from NATS KV, honoring the short
     * in-memory cache. Returns empty list on any failure (NATS down,
     * bucket missing, deserialisation error) — caller handles via Optional.
     *
     * Public so callers in other packages (notably ChatService) can look
     * up a server's endpoint by name when recording observed latency.
     */
    public List<ServerState> readState() {
        CachedSnapshot snapshot = snapshot();
        return snapshot == null ? List.of() : snapshot.states();
    }

    /**
     * The operator's server-state documents behind {@link #readState}, stale ones left out, from the
     * same cached snapshot. The placement service hands these to the agents it places for, which
     * hold no grant on the cluster bucket; they parse them with {@link #statesFrom}.
     */
    public List<JsonNode> readStateDocuments() {
        CachedSnapshot snapshot = snapshot();
        return snapshot == null ? List.of() : snapshot.documents();
    }

    /**
     * Where the server-state documents come from when they are not read from the NATS bucket: an
     * agent places through the placement service and holds no grant on the cluster bucket. A source
     * that throws leaves the caller with no state, exactly like an unreachable bucket. Null restores
     * the bucket.
     */
    public void useStateDocuments(StateDocuments source) {
        this.documentSource.set(source);
        cache.set(null);
    }

    /** A source of server-state documents. */
    @FunctionalInterface
    public interface StateDocuments {
        /** The documents, as the operator publishes them; throws when they cannot be had. */
        List<JsonNode> read() throws java.io.IOException;
    }

    /** The server states in {@code documents}: unreadable and stale ones are left out. */
    public static List<ServerState> statesFrom(List<JsonNode> documents) {
        List<ServerState> states = new ArrayList<>();
        for (JsonNode doc : documents) {
            parsedFresh(doc, "document").ifPresent(states::add);
        }
        return states;
    }

    private CachedSnapshot snapshot() {
        CachedSnapshot cached = cache.get();
        if (cached != null && cached.isFresh()) {
            return cached;
        }
        try {
            StateDocuments override = documentSource.get();
            List<JsonNode> documents = override == null ? readBucketDocuments() : override.read();
            List<JsonNode> fresh = new ArrayList<>();
            List<ServerState> states = new ArrayList<>();
            for (JsonNode doc : documents) {
                parsedFresh(doc, doc.path("name").asText("?")).ifPresent(ps -> {
                    states.add(ps);
                    fresh.add(doc);
                });
            }
            lastReadError = null;
            CachedSnapshot read = new CachedSnapshot(states, fresh, Instant.now());
            cache.set(read);
            return read;
        } catch (NoStateSourceException e) {
            lastReadError = e.getMessage();
            return null;
        } catch (Exception e) {
            // The source answered with an error: callers get no state (and fall back), but the
            // failure is reported and kept apart from an empty bucket.
            lastReadError = e.toString();
            ai.kubemoot.agent.nats.KvKeys.warnReadFailure(log, STATE_BUCKET, "server state", e);
            return null;
        }
    }

    private static final class NoStateSourceException extends Exception {
        NoStateSourceException(String message) {
            super(message);
        }
    }

    private List<JsonNode> readBucketDocuments() throws Exception {
        Connection conn = natsProvider.isAvailable() ? natsProvider.getConnection() : null;
        if (conn == null) {
            throw new NoStateSourceException("NATS unavailable");
        }
        KeyValue kv = conn.keyValue(STATE_BUCKET);
        List<JsonNode> documents = new ArrayList<>();
        for (String key : ai.kubemoot.agent.nats.KvKeys.list(conn, STATE_BUCKET)) {
            try {
                var entry = kv.get(key);
                if (entry != null && entry.getValue() != null) {
                    // readTree + manual mapping, NOT readValue(.., ServerState.class): ServerState is
                    // a record, and Jackson record deserialisation fails SILENTLY in GraalVM native.
                    documents.add(objectMapper.readTree(entry.getValue()));
                }
            } catch (Exception e) {
                log.debug("Skipping unreadable server state for key {}: {}", key, e.getMessage());
            }
        }
        return documents;
    }

    /**
     * Parses one document and drops a stale one: a server whose lastProbedAt is far older than the
     * operator's probe cycle is an orphan (a deleted ModelServer CR whose state was never reaped, or
     * a test fixture), and ranking it adds a phantom GPU.
     */
    private static Optional<ServerState> parsedFresh(JsonNode doc, String label) {
        try {
            ServerState ps = fromJson(doc);
            if (isStaleState(ps.lastProbedAt())) {
                log.warn("Ignoring stale server state '{}' (lastProbedAt={} > {} old) - orphaned entry, no live ModelServer",
                        ps.name(), ps.lastProbedAt(), STATE_STALE_AFTER);
                return Optional.empty();
            }
            return Optional.of(ps);
        } catch (Exception e) {
            log.debug("Skipping unreadable server state {}: {}", label, e.getMessage());
            return Optional.empty();
        }
    }

    /**
     * Build a {@link ServerState} from the operator-published JSON via
     * manual tree navigation. Native-safe (no record reflection). Field
     * names mirror the operator's ServerState struct json tags in
     * modelserver_controller.go. {@code path(...)} returns MissingNode for
     * absent keys, so {@code asText/asInt/asBoolean} fall back to the
     * supplied default — tolerant of partial/older documents.
     */
    static ServerState fromJson(JsonNode n) {
        List<String> loaded = new ArrayList<>();
        JsonNode lm = n.path("loadedModels");
        if (lm.isArray()) {
            lm.forEach(m -> loaded.add(m.asText()));
        }
        // v2 fields — both optional. fromJson returns defaults (0, empty
        // map) when the operator hasn't published them yet. ServerState
        // returns 0 headroom in that case so the selector falls back to
        // its static endpoint rather than over-committing on phantom VRAM.
        java.util.Map<String, Long> footprints = longMapField(n, "loadedModelFootprintsMiB");
        // v3 field: available-model on-disk sizes for cold-start footprint estimation.
        // Absent in older operator versions - default to empty map (graceful degradation).
        java.util.Map<String, Long> availFootprints = longMapField(n, "availableModelFootprintsMiB");
        return new ServerState(
                n.path("name").asText(""),
                n.path("endpoint").asText(""),
                n.path("maxParallel").asInt(0),
                n.path("activeCount").asInt(0),
                n.path("queueDepth").asInt(0),
                loaded,
                n.path("ready").asBoolean(false),
                n.path("lastProbedAt").asText(""),
                n.path("totalVramMiB").asLong(0L),
                footprints,
                availFootprints,
                n.path("contextLength").asLong(0L),
                longMapField(n, "loadedModelContextLengths"),
                speedsField(n),
                n.path("engine").isTextual() ? n.path("engine").asText() : "",
                stringMapField(n, "modelEndpoints"),
                optionalInt(n, "requestsRunning"),
                optionalInt(n, "requestsWaiting"),
                optionalDouble(n, "kvCacheUsage"),
                longMapField(n, "switchCostMs"),
                stringMapField(n, "modelStates"),
                buildsField(n),
                n.path("fixedModel").isTextual() ? n.path("fixedModel").asText() : null,
                servingField(n)
        );
    }

    /** A numeric field as an Integer; null when absent or not a number, so a reported 0 stays distinct. */
    static Integer optionalInt(JsonNode n, String field) {
        JsonNode v = n.path(field);
        return v.isNumber() ? Integer.valueOf(v.asInt()) : null;
    }

    /** A numeric field as a Double; null when absent or not a number. */
    static Double optionalDouble(JsonNode n, String field) {
        JsonNode v = n.path(field);
        return v.isNumber() ? Double.valueOf(v.asDouble()) : null;
    }

    /** A JSON object of strings, by key; empty when absent or not an object. Non-text values are skipped. */
    static Map<String, String> stringMapField(JsonNode n, String field) {
        Map<String, String> out = new HashMap<>();
        JsonNode node = n.path(field);
        if (node.isObject()) {
            node.fields().forEachRemaining(e -> {
                if (e.getValue().isTextual()) {
                    out.put(e.getKey(), e.getValue().asText());
                }
            });
        }
        return out;
    }

    /** The {@code modelBuilds} object, by model; empty when absent or malformed. An entry with no id is skipped. */
    static Map<String, ModelBuild> buildsField(JsonNode n) {
        Map<String, ModelBuild> out = new HashMap<>();
        JsonNode node = n.path("modelBuilds");
        if (node.isObject()) {
            node.fields().forEachRemaining(e -> {
                JsonNode b = e.getValue();
                if (b.isObject() && b.path("id").isTextual() && !b.path("id").asText().isEmpty()) {
                    out.put(e.getKey(), new ModelBuild(b.path("id").asText(), b.path("repo").asText(""),
                            b.path("revision").asText(""), b.path(QUANTIZATION).asText(""),
                            b.path("tag").asText(""), b.path("digest").asText("")));
                }
            });
        }
        return out;
    }

    /** The {@code modelServing} object, by model; empty when absent or malformed. */
    static Map<String, ModelServing> servingField(JsonNode n) {
        Map<String, ModelServing> out = new HashMap<>();
        JsonNode node = n.path("modelServing");
        if (node.isObject()) {
            node.fields().forEachRemaining(e -> {
                JsonNode s = e.getValue();
                if (s.isObject()) {
                    out.put(e.getKey(), new ModelServing(s.path("maxConcurrentSequences").asInt(0),
                            s.path("kvCachePrecision").asText(""), s.path(QUANTIZATION).path("method").asText(""),
                            s.path(QUANTIZATION).path("bits").asInt(0)));
                }
            });
        }
        return out;
    }

    /** The {@code modelSpeeds} object, by model; empty when absent or malformed. */
    static Map<String, ModelSpeed> speedsField(JsonNode n) {
        Map<String, ModelSpeed> out = new HashMap<>();
        JsonNode node = n.path("modelSpeeds");
        if (node.isObject()) {
            node.fields().forEachRemaining(e -> {
                JsonNode m = e.getValue();
                if (m.isObject()) {
                    out.put(e.getKey(), new ModelSpeed(m.path("loadMs").asLong(0L),
                            m.path("promptTokensPerSecond").asLong(0L), m.path("generateTokensPerSecond").asLong(0L),
                            m.path("observedGenerateTokensPerSecond").asLong(0L), m.path("observedSamples").asInt(0),
                            ModelSpeed.loadFactors(m.path("loadFactors"))));
                }
            });
        }
        return out;
    }

    /**
     * Parse a JSON object field of {@code {model: sizeMiB}} into a string-to-long
     * map, returning an empty (mutable) map when the field is absent or not an
     * object. Pure extraction of the duplicated footprint-map parse in
     * {@link #fromJson}; absent values default to {@code 0L} as before.
     */
    private static java.util.Map<String, Long> longMapField(JsonNode n, String field) {
        java.util.Map<String, Long> out = new java.util.HashMap<>();
        JsonNode node = n.path(field);
        if (node.isObject()) {
            node.fields().forEachRemaining(e -> out.put(e.getKey(), e.getValue().asLong(0L)));
        }
        return out;
    }

    /** Serves {@code states} as the fresh server-state snapshot. Test-only. */
    void useStatesForTest(List<ServerState> states) {
        cache.set(new CachedSnapshot(states, Instant.now()));
    }

    /** Force the cache to refresh on next call. Test-only; not part of normal use. */
    void invalidateCacheForTest() {
        cache.set(null);
    }

    private record CachedSnapshot(List<ServerState> states, List<JsonNode> documents, Instant fetchedAt) {
        CachedSnapshot(List<ServerState> states, Instant fetchedAt) {
            this(states, List.of(), fetchedAt);
        }

        boolean isFresh() {
            return Instant.now().isBefore(fetchedAt.plus(CACHE_TTL));
        }
    }
}
