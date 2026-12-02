package ai.kubemoot.agent.memory;

import ai.kubemoot.agent.config.AgentProperties;
import jakarta.enterprise.inject.Instance;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertSame;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

class CrewMemoryProducerTest {

    @SuppressWarnings("unchecked")
    private static <T> Instance<T> instanceOf(T bean) {
        Instance<T> instance = mock(Instance.class);
        when(instance.get()).thenReturn(bean);
        return instance;
    }

    @Test
    void theStoreIsOffByDefaultSoRunningCrewsKeepTheirMemory() {
        var nats = mock(CrewMemoryClient.class);
        var store = mock(StoreCrewMemory.class);
        var natsInstance = instanceOf(nats);
        var storeInstance = instanceOf(store);
        var props = mock(AgentProperties.class);
        var producer = new CrewMemoryProducer(props, natsInstance, storeInstance);
        assertSame(nats, producer.select(false));
        verify(storeInstance, never()).get();
    }

    @Test
    void turningTheFlagOnSelectsTheStoreAndNeverBuildsTheNatsClient() {
        var nats = mock(CrewMemoryClient.class);
        var store = mock(StoreCrewMemory.class);
        var natsInstance = instanceOf(nats);
        var producer = new CrewMemoryProducer(mock(AgentProperties.class), natsInstance, instanceOf(store));
        assertSame(store, producer.select(true));
        verify(natsInstance, never()).get();
    }

    @Test
    void theFlagIsReadFromTheMemoryStoreSettings() {
        var props = mock(AgentProperties.class, org.mockito.Mockito.RETURNS_DEEP_STUBS);
        when(props.memory().store().enabled()).thenReturn(true);
        var store = mock(StoreCrewMemory.class);
        var producer = new CrewMemoryProducer(props, instanceOf(mock(CrewMemoryClient.class)), instanceOf(store));
        assertSame(store, producer.crewMemory());
    }
}
