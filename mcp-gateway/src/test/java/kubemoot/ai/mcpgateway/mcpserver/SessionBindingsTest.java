package kubemoot.ai.mcpgateway.mcpserver;

import org.junit.jupiter.api.Test;

import java.lang.ref.WeakReference;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** A binding lives as long as its session, is never made for an unknown id, and ends on request. */
class SessionBindingsTest {

    private static final String SESSION = "s-1";
    private static final String CALLER = "agent-one";

    private final SessionBindings bindings = new SessionBindings();

    @Test
    void aLiveSessionIsBoundToItsOpener() {
        Object session = new Object();
        bindings.bind(SESSION, CALLER, session);

        assertEquals(CALLER, bindings.opener(SESSION).orElseThrow());
        assertEquals(1, bindings.size());
    }

    @Test
    void anUnknownOrNullIdHasNoOpenerAndIsNeverAdopted() {
        assertTrue(bindings.opener("never-opened").isEmpty());
        assertTrue(bindings.opener(null).isEmpty());
        assertEquals(0, bindings.size());
    }

    @Test
    void theBindingEndsWhenItsSessionObjectIsGone() {
        WeakReference<Object> session = new WeakReference<>(new Object());
        bindings.bind(SESSION, CALLER, session);
        assertEquals(1, bindings.size());

        session.clear(); // what the collector does once the SDK has dropped the session

        assertTrue(bindings.opener(SESSION).isEmpty());
        assertEquals(0, bindings.size());
    }

    @Test
    void aBindingOfAGoneSessionIsSweptWhenTheNextSessionIsBound() {
        WeakReference<Object> gone = new WeakReference<>(new Object());
        bindings.bind("gone", CALLER, gone);
        gone.clear();

        bindings.bind(SESSION, CALLER, new Object());

        assertEquals(1, bindings.size());
        assertTrue(bindings.opener("gone").isEmpty());
    }

    @Test
    void releaseEndsABindingAtOnceAndToleratesAnUnknownId() {
        bindings.bind(SESSION, CALLER, new Object());

        bindings.release(SESSION);
        bindings.release("never-opened");
        bindings.release(null);

        assertTrue(bindings.opener(SESSION).isEmpty());
    }

    @Test
    void endedSessionsAreSweptOncePerBatchOfBindsAndNotOnEveryBind() {
        WeakReference<Object> gone = new WeakReference<>(new Object());
        bindings.bind("gone", CALLER, gone);
        gone.clear();

        for (int i = 2; i < SessionBindings.SWEEP_EVERY; i++) {
            bindings.bind("live-" + i, CALLER, new Object());
        }
        assertEquals(SessionBindings.SWEEP_EVERY - 1, bindings.held(), "no sweep before the batch is full");

        bindings.bind("live-last", CALLER, new Object());

        assertEquals(SessionBindings.SWEEP_EVERY - 1, bindings.held(), "the sweep removed the ended session");
        assertTrue(bindings.opener("gone").isEmpty());
    }
}
