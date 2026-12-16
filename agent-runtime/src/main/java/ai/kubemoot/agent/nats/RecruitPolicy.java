package ai.kubemoot.agent.nats;

import java.util.Locale;
import java.util.Optional;

/**
 * When and how the coordinator may ask for help, as the crew's consensus archetype declares (the operator
 * writes it into the coordinator's environment). Absent or unknown means the coordinator never asks: a crew
 * whose archetype says nothing about recruiting behaves as it always has. The operator counts the requests of a
 * thread again and decides; the count here is advisory.
 */
final class RecruitPolicy {

    /** When the coordinator may ask. */
    enum When { NEVER, GAP }

    /** What a request asks for: a seat at the table, or an independent sub-crew. */
    enum Scope {
        AGENT("agent"), CREW("crew");

        private final String wire;

        Scope(String wire) {
            this.wire = wire;
        }

        String wire() {
            return wire;
        }
    }

    /** The requests per thread when the archetype sets none (the CRD's default). */
    static final int DEFAULT_MAX_PER_DISCUSSION = 1;
    /** The most the CRD allows. */
    static final int MAX_ALLOWED = 4;

    static final RecruitPolicy NEVER = new RecruitPolicy(When.NEVER, Scope.AGENT, false, "", 0);

    private final When when;
    private final Scope scope;
    private final boolean both;
    private final String signal;
    private final int maxPerDiscussion;

    private RecruitPolicy(When when, Scope scope, boolean both, String signal, int maxPerDiscussion) {
        this.when = when;
        this.scope = scope;
        this.both = both;
        this.signal = signal;
        this.maxPerDiscussion = maxPerDiscussion;
    }

    /** The policy the four environment values declare; anything absent or unknown is the safe reading. */
    static RecruitPolicy of(Optional<String> when, Optional<String> scope, Optional<String> signal,
                            Optional<Integer> maxPerDiscussion) {
        if (parseWhen(when) != When.GAP) {
            return NEVER;
        }
        int max = maxPerDiscussion.orElse(DEFAULT_MAX_PER_DISCUSSION);
        return new RecruitPolicy(When.GAP, parseScope(scope), parseBoth(scope), signal.map(String::strip).orElse(""),
                Math.max(0, Math.min(max, MAX_ALLOWED)));
    }

    private static When parseWhen(Optional<String> raw) {
        return raw.map(v -> v.strip().toLowerCase(Locale.ROOT)).filter("gap"::equals).isPresent() ? When.GAP : When.NEVER;
    }

    private static Scope parseScope(Optional<String> raw) {
        return raw.map(v -> v.strip().toLowerCase(Locale.ROOT)).filter("crew"::equals).isPresent() ? Scope.CREW : Scope.AGENT;
    }

    private static boolean parseBoth(Optional<String> raw) {
        return raw.map(v -> v.strip().toLowerCase(Locale.ROOT)).filter("both"::equals).isPresent();
    }

    /** True when the archetype lets the coordinator ask for this kind of help: its scope, or both. */
    boolean allows(Scope wanted) {
        return both || scope == wanted;
    }

    /** True when the archetype lets the coordinator ask at all. */
    boolean mayAsk() {
        return when == When.GAP && maxPerDiscussion > 0;
    }

    Scope scope() {
        return scope;
    }

    /** The archetype signal that carries a request; empty when none is named. */
    String signal() {
        return signal;
    }

    int maxPerDiscussion() {
        return maxPerDiscussion;
    }
}
