package ai.kubemoot.placement;

import ai.kubemoot.placement.MootBudgetLedger.Exhausted;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.micrometer.core.instrument.Counter;
import io.micrometer.core.instrument.MeterRegistry;
import io.micrometer.core.instrument.simple.SimpleMeterRegistry;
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
    private final MeterRegistry registry;

    @Inject
    public MootBudgetMeter(NatsConnection nats, ObjectMapper mapper, MeterRegistry registry) {
        this(() -> {
            try {
                return new NatsBudgetStore(nats.require());
            } catch (IOException e) {
                throw new IllegalStateException(e.getMessage(), e);
            }
        }, mapper, System::currentTimeMillis, registry);
    }

    MootBudgetMeter(Supplier<BudgetStore> store, ObjectMapper mapper, java.util.function.LongSupplier clock) {
        this(store, mapper, clock, new SimpleMeterRegistry());
    }

    MootBudgetMeter(Supplier<BudgetStore> store, ObjectMapper mapper, java.util.function.LongSupplier clock,
                    MeterRegistry registry) {
        this.store = store;
        this.mapper = mapper;
        this.clock = clock;
        this.registry = registry;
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
            // the call's use is lost, and the count says so: a Moot can run past its limit by what was lost
            Counter.builder("kubemoot_moot_budget_dropped_writes_total")
                    .description("Finished calls whose use could not be added to a Moot's budget")
                    .register(registry).increment();
            log.warn("The use of {} could not be added to its budget: {}", namespace, e.getMessage());
        }
    }
}
