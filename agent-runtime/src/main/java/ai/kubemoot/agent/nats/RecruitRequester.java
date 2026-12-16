package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.logging.LogContent;
import com.fasterxml.jackson.databind.ObjectMapper;
import jakarta.enterprise.context.ApplicationScoped;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.atomic.AtomicInteger;

/**
 * Publishes the coordinator's request for help to the crew's recruit subject, when the crew's archetype lets it.
 * The operator decides: it checks the formation switch, the pool's limits, the budget and the approval mode, and
 * counts the thread's requests itself. The count here only stops a coordinator from asking again and again.
 * This class holds no harness behavior: a few lines of archetype reading and a publish.
 */
@ApplicationScoped
public class RecruitRequester {

    private static final Logger log = LoggerFactory.getLogger(RecruitRequester.class);

    /** What became of an attempt to ask. */
    enum Outcome { PUBLISHED, NOT_ALLOWED, OVER_LIMIT, NO_BUS, FAILED }

    private final NatsConnectionProvider natsProvider;
    private final ObjectMapper mapper;
    private final RecruitPolicy policy;
    private final Map<String, AtomicInteger> asked = new ConcurrentHashMap<>();

    public RecruitRequester(NatsConnectionProvider natsProvider, AgentProperties properties, ObjectMapper mapper) {
        this.natsProvider = natsProvider;
        this.mapper = mapper;
        var d = properties.discuss();
        this.policy = RecruitPolicy.of(d.recruitWhen(), d.recruitScope(), d.recruitSignal(), d.recruitMaxPerDiscussion());
    }

    RecruitPolicy policy() {
        return policy;
    }

    /** Asks, unless the archetype never lets the coordinator, the thread has used its allowance, or there is no bus. */
    Outcome request(RecruitRequest request) {
        if (!policy.mayAsk()) {
            return Outcome.NOT_ALLOWED;
        }
        var conn = natsProvider.getConnection();
        if (conn == null) {
            return Outcome.NO_BUS;
        }
        AtomicInteger count = asked.computeIfAbsent(request.threadId(), t -> new AtomicInteger());
        if (count.incrementAndGet() > policy.maxPerDiscussion()) {
            count.decrementAndGet();
            return Outcome.OVER_LIMIT;
        }
        try {
            conn.publish(natsProvider.scope().recruitSubject(), request.toBytes(mapper));
            return Outcome.PUBLISHED;
        } catch (RuntimeException e) {
            count.decrementAndGet();
            log.warn("Could not publish the request for help: {}", LogContent.reason(e));
            return Outcome.FAILED;
        }
    }

    /** Forgets a thread's count when the thread closes. */
    void forget(String threadId) {
        asked.remove(threadId);
    }
}
