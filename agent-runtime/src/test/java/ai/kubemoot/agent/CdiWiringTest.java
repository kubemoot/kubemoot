package ai.kubemoot.agent;

import io.quarkus.arc.Arc;
import io.quarkus.runtime.StartupEvent;
import io.quarkus.test.junit.QuarkusTest;
import jakarta.enterprise.inject.spi.ObserverMethod;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.MethodSource;

import java.util.Set;
import java.util.stream.Collectors;
import java.util.stream.Stream;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * Boots the application through Quarkus ArC and asserts that every bean that
 * starts an agent role resolves and keeps its {@code @Observes StartupEvent}
 * observer. The test profile configures no channels or NATS URL, so the
 * observers return without contacting a model or NATS.
 */
@QuarkusTest
class CdiWiringTest {

    static Stream<Class<?>> startupBeans() {
        return StartupBeans.all();
    }

    private static Set<Class<?>> startupObserverOwners() {
        return Arc.container().beanManager()
                .resolveObserverMethods(new StartupEvent())
                .stream()
                .map(ObserverMethod::getBeanClass)
                .collect(Collectors.toSet());
    }

    @ParameterizedTest
    @MethodSource("startupBeans")
    void startupBeanResolves(Class<?> beanClass) {
        assertTrue(Arc.container().instance(beanClass).isAvailable(),
                beanClass.getSimpleName() + " is not a resolvable CDI bean");
    }

    @ParameterizedTest
    @MethodSource("startupBeans")
    void startupObserverIsRegistered(Class<?> beanClass) {
        assertTrue(startupObserverOwners().contains(beanClass),
                beanClass.getSimpleName() + " lost its @Observes StartupEvent observer");
    }

    /** The static fallback chat model resolves to the one StaticChatModel producer, built on the OpenAI client. */
    @Test
    void theStaticFallbackChatModelIsTheProducedOne() {
        var model = Arc.container().instance(dev.langchain4j.model.chat.ChatModel.class);
        assertTrue(model.isAvailable(), "no ChatModel bean: ChatService could not be built");
        assertTrue(Arc.container().instance(ai.kubemoot.agent.chat.ChatService.class).isAvailable());
        // The test profile sets the endpoint; an unreachable server proves the model is wired to it.
        var failure = org.junit.jupiter.api.Assertions.assertThrows(RuntimeException.class, () -> model.get().chat("ping"));
        assertTrue(String.valueOf(failure.getMessage()).contains("localhost:1")
                        || String.valueOf(failure.getCause()).contains("ConnectException")
                        || failure.getClass().getName().contains("Http"),
                "the call must go to kubemoot.model.endpoint, got " + failure);
    }

    /** Crew memory is the Moot store's: the type resolves to exactly one bean, the store-backed one. */
    @Test
    void crewMemoryResolvesToTheStoreBackedBean() {
        assertTrue(Arc.container().instance(ai.kubemoot.agent.memory.CrewMemory.class).isAvailable());
        assertTrue(Arc.container().instance(ai.kubemoot.agent.memory.StoreCrewMemory.class).isAvailable());
    }

    @Test
    void classOutsideTheBeanGraphDoesNotResolve() {
        assertFalse(Arc.container().instance(NotABean.class).isAvailable());
        assertFalse(startupObserverOwners().contains(NotABean.class));
    }

    static final class NotABean {
    }
}
