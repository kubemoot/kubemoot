package kubemoot.ai.mcpgateway.authz;

import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Optional;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The registry the operator pushes: parsed as a tree, replaced whole, and empty until the first one arrives. */
class CallerRegistryTest {

    private static final String NS = "ns";
    private static final String ACCOUNT = "pilot-agents";
    private static final String ONE = """
        {"callers":[{"namespace":"ns","serviceAccount":"pilot-agents","crew":"pilot",
          "agents":[{"enabledTools":["search"]},{"disabledTools":["srv/delete"]}]}]}""";

    private final ObjectMapper mapper = new ObjectMapper();

    private CallerRegistry registryWith(String json) throws Exception {
        CallerRegistry registry = new CallerRegistry();
        registry.replace(mapper.readTree(json));
        return registry;
    }

    @Test
    void aRegistryThatNeverArrivedIsNotReadyAndHoldsNoCaller() {
        CallerRegistry registry = new CallerRegistry();
        assertFalse(registry.ready());
        assertEquals(Optional.empty(), registry.lookup(NS, ACCOUNT));
    }

    @Test
    void anEmptyRegistryIsReadyAndAdmitsNobody() throws Exception {
        CallerRegistry registry = registryWith("{\"callers\":[]}");
        assertTrue(registry.ready());
        assertEquals(Optional.empty(), registry.lookup(NS, ACCOUNT));
    }

    @Test
    void aCallerIsFoundByNamespaceAndAccountWithItsAgentsLists() throws Exception {
        CallerRegistry registry = registryWith(ONE);
        Caller caller = registry.lookup(NS, ACCOUNT).orElseThrow();
        assertEquals("pilot", caller.crew());
        assertEquals(2, caller.agents().size());
        assertEquals(List.of("search"), caller.agents().get(0).enabledTools());
        assertEquals(List.of("srv/delete"), caller.agents().get(1).disabledTools());
        assertEquals(Optional.empty(), registry.lookup("other", ACCOUNT), "the namespace is part of the identity");
    }

    @Test
    void aBadBodyIsRefusedAndTheRegistryStaysAsItWas() throws Exception {
        CallerRegistry registry = registryWith(ONE);
        for (String bad : List.of("{}", "{\"callers\":{}}",
                "{\"callers\":[{\"serviceAccount\":\"a\",\"agents\":[{}]}]}",
                "{\"callers\":[{\"namespace\":\"n\",\"serviceAccount\":\"a\"}]}",
                "{\"callers\":[{\"namespace\":\"n\",\"serviceAccount\":\"a\",\"agents\":[]}]}",
                "{\"callers\":[{\"namespace\":\"n\",\"serviceAccount\":\"a\",\"agents\":[{\"enabledTools\":\"x\"}]}]}",
                "{\"callers\":[{\"namespace\":\"n\",\"serviceAccount\":\"a\",\"agents\":[{\"enabledTools\":[\"\"]}]}]}",
                "{\"callers\":[{\"namespace\":1,\"serviceAccount\":\"a\",\"agents\":[{}]}]}",
                "{\"callers\":[{\"namespace\":\"n\",\"serviceAccount\":\"a\",\"agents\":[{}]},"
                        + "{\"namespace\":\"n\",\"serviceAccount\":\"a\",\"agents\":[{}]}]}")) {
            assertThrows(IllegalArgumentException.class, () -> registry.replace(mapper.readTree(bad)), bad);
        }
        assertThrows(IllegalArgumentException.class, () -> registry.replace(null));
        assertTrue(registry.lookup(NS, ACCOUNT).isPresent(), "a refused body changes nothing");
    }

    @Test
    void aReplacementWithoutAnAgentRemovesItsAccount() throws Exception {
        CallerRegistry registry = registryWith(ONE);
        registry.replace(mapper.readTree("{\"callers\":[]}"));
        assertEquals(Optional.empty(), registry.lookup(NS, ACCOUNT));
    }

    /** Readers see a whole registry, the old or the new, while the operator replaces it. */
    @Test
    void lookupsDuringReplacementsNeverSeeAHalfRegistry() throws Exception {
        CallerRegistry registry = registryWith(ONE);
        var other = mapper.readTree(ONE.replace("search", "read"));
        var original = mapper.readTree(ONE);
        AtomicBoolean stop = new AtomicBoolean();
        AtomicInteger torn = new AtomicInteger();
        Thread writer = Thread.ofPlatform().start(() -> {
            for (int i = 0; i < 2000; i++) {
                registry.replace(i % 2 == 0 ? other : original);
            }
            stop.set(true);
        });
        List<Thread> readers = new java.util.ArrayList<>();
        for (int i = 0; i < 4; i++) {
            readers.add(Thread.ofPlatform().start(() -> {
                while (!stop.get()) {
                    if (!whole(registry.lookup(NS, ACCOUNT).orElse(null))) {
                        torn.incrementAndGet();
                    }
                }
            }));
        }
        writer.join();
        for (Thread reader : readers) {
            reader.join();
        }
        assertEquals(0, torn.get());
        assertEquals(1, registry.size());
    }

    private static boolean whole(Caller caller) {
        if (caller == null || caller.agents().size() != 2) {
            return false;
        }
        List<String> first = caller.agents().get(0).enabledTools();
        return first.equals(List.of("search")) || first.equals(List.of("read"));
    }
}
