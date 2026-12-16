package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.ObjectMapper;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.util.Map;
import java.util.Optional;
import java.util.UUID;
import java.util.concurrent.ConcurrentHashMap;
import java.util.function.Supplier;

/**
 * The coordinator's side of asking for help, in one place: a signal the archetype names starts the planner, a plan
 * becomes a request on the recruit stream, the thread holds until the operator's status says the help is there (or
 * is not coming), and an independent sub-crew is briefed through the Moot's door as a peer call once it is Ready.
 * Nothing here waits a set time and nothing matches words: the trigger is a declared signal kind, the decision is the
 * model's, and every step after it follows a status the operator wrote.
 */
final class RecruitFlow {

    private static final Logger log = LoggerFactory.getLogger(RecruitFlow.class);

    /** The thread a request serves, and who asked: ids only, plus the person's question for the planner. */
    record Turn(String threadId, String conversationId, String principalId, String userQuery) {}

    /** Asks another crew a question through the door: the peer call. */
    @FunctionalInterface
    interface Briefer {
        void ask(Turn turn, String crew, String brief);
    }

    private final ObjectMapper mapper;
    private final RecruitRequester requester;
    private final RecruitPlanner planner;
    private final Supplier<String> catalog;
    private final Briefer briefer;
    private final Supplier<String> ids;
    /** The briefs of sub-crew requests, kept until the sub-crew is Ready; never sent anywhere else. */
    private final Map<String, String> briefs = new ConcurrentHashMap<>();

    RecruitFlow(ObjectMapper mapper, RecruitRequester requester, RecruitPlanner planner, Supplier<String> catalog,
                Briefer briefer, Supplier<String> ids) {
        this.mapper = mapper;
        this.requester = requester;
        this.planner = planner;
        this.catalog = catalog;
        this.briefer = briefer;
        this.ids = ids;
    }

    static Supplier<String> randomIds() {
        return () -> UUID.randomUUID().toString();
    }

    /** True when a message of this kind, said at the table, is the signal the archetype names to ask for help. */
    boolean isTrigger(String signalKind) {
        RecruitPolicy policy = requester.policy();
        return policy.mayAsk() && !policy.signal().isBlank() && policy.signal().equals(signalKind);
    }

    /**
     * Considers a request after the archetype's signal. The model decides whether the discussion needs help and which
     * kind; the request goes out only when it names something the catalog has.
     *
     * @return true when a request was published and the thread now holds
     */
    boolean onSignal(RecruitHold hold, Turn turn, String signalKind, String finding) {
        if (!isTrigger(signalKind)) {
            return false;
        }
        RecruitCatalog options = RecruitCatalog.parse(mapper, catalog.get());
        Optional<RecruitPlanner.Plan> plan = planner.plan(requester.policy(), options, turn.userQuery(), finding);
        if (plan.isEmpty()) {
            return false;
        }
        return publish(hold, turn, plan.get());
    }

    private boolean publish(RecruitHold hold, Turn turn, RecruitPlanner.Plan plan) {
        String requestId = ids.get();
        RecruitRequest request;
        try {
            request = RecruitRequest.of(mapper, requestId, turn.threadId(), Optional.ofNullable(turn.conversationId()),
                    plan.scope(), plan.templates(), plan.definition().isBlank() ? Optional.empty() : Optional.of(plan.definition()),
                    plan.purpose(), RecruitRequest.hash(turn.principalId() == null ? "" : turn.principalId()), plan.crewOnlyMemory());
        } catch (IllegalArgumentException e) {
            log.debug("A plan for help broke the contract: {}", e.getMessage());
            return false;
        }
        if (requester.request(request) != RecruitRequester.Outcome.PUBLISHED) {
            return false;
        }
        hold.begin(requestId);
        if (plan.scope() == RecruitPolicy.Scope.CREW) {
            briefs.put(requestId, plan.brief());
        }
        return true;
    }

    /**
     * Applies the operator's status of a request. The hold ends when the help is there or is not coming; a Ready
     * sub-crew is briefed with the brief the coordinator wrote, once.
     */
    void onStatus(RecruitHold hold, Turn turn, RecruitStatus status) {
        if (!hold.has(status.requestId())) {
            return;
        }
        if (status.isReady() && !status.crew().isBlank()) {
            // Brief first: the door's peer call holds the thread from its own message, so the thread is never
            // released between the sub-crew being ready and the call being made.
            String brief = briefs.remove(status.requestId());
            if (brief != null) {
                briefer.ask(turn, status.crew(), brief);
            }
        }
        hold.apply(status.requestId(), status.phase());
        if (status.endedWithoutHelp()) {
            briefs.remove(status.requestId());
        }
    }
}
