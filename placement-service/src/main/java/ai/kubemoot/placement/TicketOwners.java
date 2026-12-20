package ai.kubemoot.placement;

import java.util.LinkedHashMap;
import java.util.Map;
import java.util.Optional;

/**
 * Which namespace claimed which ticket, so a release that reports usage is counted against the right
 * Moot. A ticket document holds no namespace, and a ticket nobody releases is dropped by its TTL, so
 * the table is bounded: past {@link #MAX_OWNERS} the oldest claim is forgotten, and its release is then
 * counted only when the caller names the namespace itself.
 */
final class TicketOwners {

    static final int MAX_OWNERS = 10_000;

    private final Map<String, String> owners = new LinkedHashMap<>() {
        @Override
        protected boolean removeEldestEntry(Map.Entry<String, String> eldest) {
            return super.size() > MAX_OWNERS;
        }
    };

    private final Map<String, Boolean> gone = new LinkedHashMap<>() {
        @Override
        protected boolean removeEldestEntry(Map.Entry<String, Boolean> eldest) {
            return super.size() > MAX_OWNERS;
        }
    };

    /** Notes that {@code namespace} holds {@code ticketId}. A blank id or namespace is not noted. */
    synchronized void claimed(String ticketId, String namespace) {
        if (ticketId != null && !ticketId.isEmpty() && namespace != null && !namespace.isEmpty()) {
            owners.put(ticketId, namespace);
        }
    }

    /** The namespace that held {@code ticketId}, forgotten as it is read; the id is remembered as released. */
    synchronized Optional<String> released(String ticketId) {
        if (ticketId != null && !ticketId.isEmpty()) {
            gone.put(ticketId, Boolean.TRUE);
        }
        return Optional.ofNullable(owners.remove(ticketId));
    }

    /** Whether {@code ticketId} was released here already, so a repeated release is not counted again. */
    synchronized boolean wasReleased(String ticketId) {
        return gone.containsKey(ticketId);
    }

    synchronized int size() {
        return owners.size();
    }
}
