package kubemoot.ai.mcpgateway.mcpserver;

import java.lang.ref.Reference;
import java.lang.ref.WeakReference;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.ConcurrentHashMap;

/**
 * Whose each MCP session is. A binding lives exactly as long as the SDK session it names: the SDK
 * holds its sessions strongly until it drops them, so a binding keeps only a weak reference to its
 * session, and one whose session is gone is no binding at all. The SDK's SSE transport drops a closed
 * session on its own and tells nobody, so a map that waited to be told would grow with every session
 * a caller ever opened; this one needs no telling. A session id the map does not hold is unknown, and
 * an unknown id is never adopted: the SDK answers it with 404.
 */
final class SessionBindings {

    /** The caller that opened a session, and the session whose life the binding shares. */
    private record Binding(String subject, Reference<?> session) {
        boolean live() {
            return session.get() != null;
        }
    }

    private final Map<String, Binding> bound = new ConcurrentHashMap<>();

    /** Binds a session to the caller that opened it, for as long as the session object lives. */
    void bind(String sessionId, String subject, Object session) {
        bind(sessionId, subject, new WeakReference<>(session));
    }

    /** Binds a session through a reference the caller controls: a test clears it to end the session. */
    void bind(String sessionId, String subject, Reference<?> session) {
        bound.values().removeIf(binding -> !binding.live());
        bound.put(sessionId, new Binding(subject, session));
    }

    /** The caller that opened the session, or empty when the session is unknown or has ended. */
    Optional<String> opener(String sessionId) {
        Binding binding = sessionId == null ? null : bound.get(sessionId);
        if (binding == null) {
            return Optional.empty();
        }
        if (!binding.live()) {
            bound.remove(sessionId, binding);
            return Optional.empty();
        }
        return Optional.of(binding.subject());
    }

    /** Ends a binding the moment its session is known to be over (a delete, a 404). */
    void release(String sessionId) {
        if (sessionId != null) {
            bound.remove(sessionId);
        }
    }

    /** The bindings whose sessions are still alive. */
    int size() {
        bound.values().removeIf(binding -> !binding.live());
        return bound.size();
    }
}
