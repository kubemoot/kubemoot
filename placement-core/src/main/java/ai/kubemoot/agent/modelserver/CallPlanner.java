package ai.kubemoot.agent.modelserver;

import jakarta.enterprise.context.ApplicationScoped;
import jakarta.enterprise.inject.Typed;
import jakarta.inject.Inject;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.time.Duration;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.Executors;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.ScheduledFuture;
import java.util.concurrent.TimeUnit;
import java.util.function.Supplier;
import java.util.function.ToLongFunction;

/**
 * Places a mulling call: which model, which server, and what to do when no
 * server has room. Also plans an agent's first call at the moment the
 * coordinator selects it, so a needed load overlaps the agent's triage.
 *
 * <p>The decision itself belongs to the configured {@link PlacementPolicy}
 * ({@link AlgorithmPlacement} by default); this class holds plans made at
 * selection and hands them to the first call.</p>
 *
 * <p>Nothing here loads a model without a selected agent behind it: a plan is made
 * only from {@link #commit}, which the discussion subscriber calls when this agent
 * is selected for a live thread. Demand forecasts only order victims.</p>
 */
@ApplicationScoped
@Typed(CallPlanner.class)
public class CallPlanner implements CallPlacement {

    private static final Logger log = LoggerFactory.getLogger(CallPlanner.class);

    /** How long a plan made at selection holds its claim when the agent never calls. */
    static final Duration HOLD_TTL = DemandBoard.INTENT_TTL;

    private final ServerSelector selector;
    private final TicketManager tickets;
    private final DemandBoard demand;
    private final PlacementPolicy policy;
    private final Map<String, Held> held = new ConcurrentHashMap<>();
    /**
     * Threads whose plan is no longer wanted (first call started, agent stood aside,
     * thread ended), with the time it happened, so a plan that finishes late is
     * dropped at once instead of holding a claim until {@link #HOLD_TTL}.
     */
    private final Map<String, Long> settled = new ConcurrentHashMap<>();
    private volatile boolean closed;
    private final ScheduledExecutorService timers = Executors.newSingleThreadScheduledExecutor(r -> {
        Thread t = new Thread(r, "call-planner-hold-expiry");
        t.setDaemon(true);
        return t;
    });

    /**
     * What a call needs placed. {@code footprint} and {@code kv} give MiB per model
     * name; {@code promptTokens} is the prompt's estimated size, which the chosen
     * server's context must hold (zero when unknown). {@code mayUnload} false
     * means the call never unloads idle models to make room: it is placed only
     * where it fits now, or not at all. {@code outputTokens} gives, per model name,
     * the tokens the call is expected to generate (from what the agent's calls of
     * this kind generated lately; 0 when unknown, which plans the default length).
     */
    public record PlacementRequest(String preferred, List<String> alternatives, List<ServerState> states,
                                   ToLongFunction<String> footprint, ToLongFunction<String> kv,
                                   long promptTokens, boolean mayUnload, ToLongFunction<String> outputTokens) {
        /** A request that plans the generation at the default length. */
        public PlacementRequest(String preferred, List<String> alternatives, List<ServerState> states,
                                ToLongFunction<String> footprint, ToLongFunction<String> kv,
                                long promptTokens, boolean mayUnload) {
            this(preferred, alternatives, states, footprint, kv, promptTokens, mayUnload, m -> 0L);
        }

        /** A request that may unload idle models when nothing fits. */
        public PlacementRequest(String preferred, List<String> alternatives, List<ServerState> states,
                                ToLongFunction<String> footprint, ToLongFunction<String> kv, long promptTokens) {
            this(preferred, alternatives, states, footprint, kv, promptTokens, true);
        }

        /** A request whose prompt size is unknown. */
        public PlacementRequest(String preferred, List<String> alternatives, List<ServerState> states,
                                ToLongFunction<String> footprint, ToLongFunction<String> kv) {
            this(preferred, alternatives, states, footprint, kv, 0L);
        }

        /** The preferred model, then the alternatives. */
        public List<String> acceptable() {
            List<String> all = new ArrayList<>();
            all.add(preferred);
            all.addAll(alternatives);
            return all;
        }
    }

    /**
     * A claimed placement. {@code evicted} lists the models unloaded to make room;
     * {@code decision} says which policy placed it, why, and what it predicted (null
     * until {@link CallPlanner#place} sets it).
     */
    public record Placement(Pick pick, String model, long footprintMiB, List<String> evicted,
                            PlacementDecision decision) {
        /** A placement whose decision is not explained yet. */
        public Placement(Pick pick, String model, long footprintMiB, List<String> evicted) {
            this(pick, model, footprintMiB, evicted, null);
        }

        /** This placement with {@code explained} as its decision. */
        public Placement withDecision(PlacementDecision explained) {
            return new Placement(pick, model, footprintMiB, evicted, explained);
        }

        /**
         * True when the placement joined a busy copy without a counted call slot (a
         * fallback queue), as opposed to a slot it holds or a load it starts.
         */
        public boolean queued() {
            return pick.queued();
        }

        /** True when the model is not resident on the chosen server yet. */
        public boolean coldLoad() {
            return !pick.server().hasModelLoaded(model);
        }
    }

    private record Held(Placement placement, ScheduledFuture<?> expiry) {}

    @Inject
    public CallPlanner(ServerSelector selector, TicketManager tickets, DemandBoard demand, PlacementPolicy policy) {
        this.selector = selector;
        this.tickets = tickets;
        this.demand = demand;
        this.policy = policy;
    }

    /** A planner that places with {@link AlgorithmPlacement}. */
    public CallPlanner(ServerSelector selector, TicketManager tickets, DemandBoard demand) {
        this(selector, tickets, demand, new AlgorithmPlacement(selector, tickets, demand));
    }

    /**
     * One placement attempt; empty when no server has room and waiting is the better
     * choice. The placement carries its {@link PlacementDecision}: the policy that
     * placed it, its reason, the alternatives and the predicted completion time. A
     * policy other than the learned one is explained from a survey of the servers
     * read before the claim, so a prediction exists whichever policy places the call.
     */
    @Override
    public Optional<Placement> place(PlacementRequest r) {
        PlacementMode mode = policy.mode();
        Optional<PlacementSurvey.Survey> survey = mode == PlacementMode.LEARNED ? Optional.empty() : surveyOf(r);
        return policy.place(r).map(p -> PlacementDecisions.explained(p, survey, mode));
    }

    /** The survey of the servers for {@code r}; a failure to survey never affects placement. */
    private Optional<PlacementSurvey.Survey> surveyOf(PlacementRequest r) {
        try {
            return PlacementSurvey.of(selector, r);
        } catch (RuntimeException e) {
            log.debug("Surveying the servers for {} failed: {}", r.preferred(), e.getMessage());
            return Optional.empty();
        }
    }

    /** The placement mode in use. */
    @Override
    public PlacementMode mode() {
        return policy.mode();
    }

    // ---- planning at selection ----

    /**
     * The agent was selected for {@code threadId}: publish its intent for
     * {@code candidates}, record the selection for prediction, and plan its first
     * call now. A plan with a claim is held for the first call (or released when the
     * thread ends or {@link #HOLD_TTL} passes); a cold load starts right away so it
     * overlaps the agent's triage.
     */
    public void commit(String threadId, List<String> candidates, Supplier<Optional<Placement>> planner) {
        commit(threadId, System.currentTimeMillis(), candidates, planner);
    }

    /**
     * {@link #commit(String, List, Supplier)} for a selection made at {@code selectedAtMs}:
     * a first call, stand-aside, or thread end recorded at or after that moment
     * settles the thread, so the plan is dropped instead of held.
     */
    public void commit(String threadId, long selectedAtMs, List<String> candidates,
                       Supplier<Optional<Placement>> planner) {
        pruneSettled();
        if (closed || isSettledSince(threadId, selectedAtMs)) {
            return;
        }
        if (demand != null) {
            demand.intend(threadId, candidates);
            demand.recordSelection(candidates);
        }
        planner.get().ifPresent(p -> {
            if (hold(threadId, selectedAtMs, p)) {
                startPlannedLoad(threadId, p);
            }
        });
    }

    /**
     * Holds {@code p} for the thread's first call; false, with its claim released, when the
     * first call started, the agent stood aside, or the thread ended while the plan was made
     * or while it was being held (nobody would take it, and its claim would keep another model
     * from loading on its server).
     */
    private boolean hold(String threadId, long selectedAtMs, Placement p) {
        if (isSettledSince(threadId, selectedAtMs)) {
            tickets.release(p.pick().ticket());
            return false;
        }
        ScheduledFuture<?> expiry = timers.schedule(() -> release(threadId), HOLD_TTL.toMillis(), TimeUnit.MILLISECONDS);
        Held mine = new Held(p, expiry);
        Held previous = held.put(threadId, mine);
        if (previous != null) {
            drop(previous);
        }
        if (isSettledSince(threadId, selectedAtMs) && held.remove(threadId, mine)) {
            drop(mine);
            return false;
        }
        return true;
    }

    private void startPlannedLoad(String threadId, Placement p) {
        if (p.coldLoad()) {
            selector.driverFor(p.pick().server()).warm(p.pick().server(), p.model(), p.pick().ticket().ticketId());
        }
        log.info("Planned first call for thread {}: {} on {}{}", threadId, p.model(), p.pick().server().name(),
                p.coldLoad() ? " (loading now)" : "");
    }

    /**
     * The plan held for this thread's first call, handed over once; the caller owns its ticket.
     * Taking settles the thread: a plan that finishes after this is released, not held.
     */
    @Override
    public Optional<Placement> takeHeld(String threadId) {
        if (threadId != null) {
            // The call is placing itself now, with or without this plan: a plan still being
            // made is dropped when it finishes, not held beside the call's own claim.
            settled.put(threadId, System.currentTimeMillis());
        }
        Held h = threadId == null ? null : held.remove(threadId);
        if (h == null) {
            return Optional.empty();
        }
        h.expiry().cancel(false);
        return Optional.of(h.placement());
    }

    /** The agent stood aside or the thread ended: release any held claim and clear its intents. */
    @Override
    public void release(String threadId) {
        if (threadId == null) {
            return;
        }
        settled.put(threadId, System.currentTimeMillis());
        Held h = held.remove(threadId);
        if (h != null) {
            drop(h);
            log.info("Released the planned claim for thread {}", threadId);
        }
        if (demand != null) {
            demand.clearIntents(threadId);
        }
    }

    private void drop(Held h) {
        h.expiry().cancel(false);
        tickets.release(h.placement().pick().ticket());
    }

    /** A call started on {@code model}: the agent's intents are fulfilled, and the use is recorded. */
    @Override
    public void callStarted(String threadId, String model) {
        if (threadId != null) {
            settled.put(threadId, System.currentTimeMillis());
        }
        if (demand == null) {
            return;
        }
        if (threadId != null) {
            demand.clearIntents(threadId);
        }
        demand.recordUse(model);
    }

    private boolean isSettledSince(String threadId, long sinceMs) {
        Long at = settled.get(threadId);
        return at != null && at >= sinceMs;
    }

    /**
     * Forgets settled threads older than twice {@link #HOLD_TTL}. A plan task for a
     * selection that old can no longer be pending; the window is doubled so a plan
     * delayed on a busy executor still sees that its thread settled.
     */
    private void pruneSettled() {
        long cutoff = System.currentTimeMillis() - 2 * HOLD_TTL.toMillis();
        settled.values().removeIf(at -> at < cutoff);
    }

    /** This agent started waiting for an accelerator for {@code model}. */
    @Override
    public void waitStarted(String model) {
        if (demand != null) {
            demand.waitStarted(model);
        }
    }

    /** This agent's wait for {@code model} ended. */
    @Override
    public void waitEnded(String model) {
        if (demand != null) {
            demand.waitEnded(model);
        }
    }

    @Override
    public void commitPlan(String threadId, long selectedAtMs, List<String> candidates,
                           Supplier<Optional<PlacementRequest>> request) {
        commit(threadId, selectedAtMs, candidates, () -> request.get().flatMap(this::place));
    }

    @Override
    public void releaseTicket(Ticket ticket) {
        if (tickets != null) {
            tickets.release(ticket);
        }
    }

    @Override
    public void recordResidency(String server, String model, long footprintMiB) {
        if (tickets != null) {
            tickets.recordResidency(server, model, footprintMiB);
        }
    }

    @Override
    public int activeCountFor(String server) {
        return tickets == null ? 0 : tickets.activeCountFor(server);
    }

    @Override
    public void recordOutcome(String server, String model, long durationMs, boolean ok) {
        if (selector != null && server != null && !server.isEmpty()) {
            selector.recordCallOutcome(server, model, durationMs, ok);
        }
    }

    @Override
    public void recordFailure(String server) {
        if (selector != null) {
            selector.recordFailure(server);
        }
    }

    /**
     * Releases every plan still held and stops the expiry timer. A planner that is closed makes no
     * further plans; placing a call on it still works.
     */
    public void close() {
        closed = true;
        held.keySet().forEach(this::release);
        timers.shutdownNow();
    }

    /** How many threads have a plan held now. */
    public int heldCount() {
        return held.size();
    }

    // Visible for testing
    boolean holds(String threadId) {
        return held.containsKey(threadId);
    }
}
