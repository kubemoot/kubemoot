package ai.kubemoot.agent.mcp;

import org.junit.jupiter.api.Tag;
import org.junit.jupiter.api.Test;

import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;

/** The session calls share: who is cut off when one of them fails. */
@Tag("short")
class SharedSessionTest {

    private final AtomicInteger opened = new AtomicInteger();
    private final List<String> closed = new ArrayList<>();
    private final SharedSession<String> sessions =
            new SharedSession<>(() -> "session-" + opened.incrementAndGet(), closed::add);

    @Test
    void callsInFlightShareOneSessionAndItStaysOpen() {
        try (var first = sessions.acquire(); var second = sessions.acquire()) {
            assertEquals(first.session(), second.session());
        }
        try (var later = sessions.acquire()) {
            assertEquals("session-1", later.session());
        }
        assertEquals(List.of(), closed);
    }

    @Test
    void aFailedCallLeavesTheOneBesideItOnAnOpenSession() {
        var failing = sessions.acquire();
        var sibling = sessions.acquire();

        failing.failed();
        failing.close();

        assertEquals(List.of(), closed, "a call is still on it");
        assertEquals("session-1", sibling.session());
        try (var next = sessions.acquire()) {
            assertEquals("session-2", next.session(), "later calls open a new one");
        }
        sibling.close();
        assertEquals(List.of("session-1"), closed);
    }

    @Test
    void twoFailuresOfOneSessionReplaceItOnceAndCloseItOnce() {
        var first = sessions.acquire();
        var second = sessions.acquire();
        first.failed();
        var replacement = sessions.acquire();

        second.failed(); // late: about the session already replaced
        first.close();
        second.close();

        assertEquals(List.of("session-1"), closed, "the replacement is untouched");
        try (var again = sessions.acquire()) {
            assertEquals("session-2", again.session());
        }
        replacement.close();
        assertEquals(List.of("session-1"), closed);
    }

    @Test
    void aSessionThatCannotBeOpenedIsTriedAgainByTheNextCall() {
        var attempts = new AtomicInteger();
        SharedSession<String> broken = new SharedSession<>(() -> {
            if (attempts.incrementAndGet() == 1) {
                throw new IllegalStateException("no server");
            }
            return "up";
        }, closed::add);

        assertThrows(IllegalStateException.class, broken::acquire);
        try (var lease = broken.acquire()) {
            assertEquals("up", lease.session());
        }
    }
}
