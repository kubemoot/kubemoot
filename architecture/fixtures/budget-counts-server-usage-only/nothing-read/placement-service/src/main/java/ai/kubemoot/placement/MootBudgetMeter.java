package ai.kubemoot.placement;

import ai.kubemoot.placement.MootBudgetLedger.Exhausted;
import com.fasterxml.jackson.databind.ObjectMapper;
import jakarta.inject.Inject;
import jakarta.inject.Singleton;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.io.IOException;
import java.util.Optional;
import java.util.function.Supplier;

/**
 * What the placement endpoints ask of the Moot budget: whether a namespace may place another call, and
 * the use of a finished one. The budget is a limit, not a dependency: when the bucket cannot be read the
 * call goes ahead and the failure is logged, as the model server and placement do not stop for a meter.
 */
@Singleton
public class MootBudgetMeter {

    private static final Logger log = LoggerFactory.getLogger(MootBudgetMeter.class);

    private final Supplier<BudgetStore> store;
    private final ObjectMapper mapper;
    private final java.util.function.LongSupplier clock;

    @Inject
    public MootBudgetMeter(NatsConnection nats, ObjectMapper mapper) {
        this(() -> {
            try {
                return new NatsBudgetStore(nats.require());
            } catch (IOException e) {
                throw new IllegalStateException(e.getMessage(), e);
            }
        }, mapper, System::currentTimeMillis);
    }

    MootBudgetMeter(Supplier<BudgetStore> store, ObjectMapper mapper, java.util.function.LongSupplier clock) {
        this.store = store;
        this.mapper = mapper;
        this.clock = clock;
    }

    /** The dimension of {@code namespace}'s budget that has run out now, or empty. */
    Optional<Exhausted> check(String namespace) {
        if (namespace == null || namespace.isEmpty()) {
            return Optional.empty();
        }
        try {
            return new MootBudgetLedger(store.get(), mapper).exhausted(namespace, clock.getAsLong());
        } catch (IOException | RuntimeException e) {
            log.warn("The budget of {} could not be read, the call is placed: {}", namespace, e.getMessage());
            return Optional.empty();
        }
    }

    /** Adds a finished call's use to {@code namespace}; tokens are the server's own figures, 0 when it gave none. */
    void record(String namespace, long tokens, long acceleratorMs) {
        if (namespace == null || namespace.isEmpty()) {
            return;
        }
        try {
            new MootBudgetLedger(store.get(), mapper).record(namespace, tokens, acceleratorMs, clock.getAsLong());
        } catch (IOException | RuntimeException e) {
            log.warn("The use of {} could not be added to its budget: {}", namespace, e.getMessage());
        }
    }
}
