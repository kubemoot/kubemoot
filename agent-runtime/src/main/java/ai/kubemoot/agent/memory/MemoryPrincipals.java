package ai.kubemoot.agent.memory;

import ai.kubemoot.agent.nats.CrewScope;
import ai.kubemoot.agent.requester.Principal;

/** Which principals have a person scope: one rule for both memory implementations. */
final class MemoryPrincipals {

    private MemoryPrincipals() {
    }

    /** The principal's id when it is a verified person whose id is usable as a scope; otherwise null. */
    static String verifiedPersonId(Principal principal) {
        if (principal == null || Principal.KIND_ANONYMOUS.equals(principal.kind())
                || !CrewScope.validPersonId(principal.id())) {
            return null;
        }
        return principal.id();
    }
}
