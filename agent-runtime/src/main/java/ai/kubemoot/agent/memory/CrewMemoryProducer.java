package ai.kubemoot.agent.memory;

import ai.kubemoot.agent.config.AgentProperties;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.enterprise.inject.Instance;
import jakarta.enterprise.inject.Produces;
import jakarta.inject.Inject;

/**
 * Chooses where crew memory lives. NATS KV from this runtime is the default and what every running
 * crew uses today; the Moot's store service takes over when the installer turns on
 * {@code kubemoot.memory.store.enabled} (the Moot wiring does that). Off by default, so nothing
 * changes for a running crew until then.
 */
@ApplicationScoped
public class CrewMemoryProducer {

    private final AgentProperties properties;
    private final Instance<CrewMemoryClient> natsMemory;
    private final Instance<StoreCrewMemory> storeMemory;

    @Inject
    public CrewMemoryProducer(AgentProperties properties, Instance<CrewMemoryClient> natsMemory,
                              Instance<StoreCrewMemory> storeMemory) {
        this.properties = properties;
        this.natsMemory = natsMemory;
        this.storeMemory = storeMemory;
    }

    @Produces
    @ApplicationScoped
    public CrewMemory crewMemory() {
        return select(properties.memory().store().enabled());
    }

    CrewMemory select(boolean storeEnabled) {
        return storeEnabled ? storeMemory.get() : natsMemory.get();
    }
}
