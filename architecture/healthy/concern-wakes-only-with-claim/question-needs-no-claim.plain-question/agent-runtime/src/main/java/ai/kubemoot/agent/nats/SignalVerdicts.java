package ai.kubemoot.agent.nats;

final class SignalVerdicts {

    static Verdict of(SignalCall call, Finding finding, boolean terminal, boolean startsRecheck) {
        if (startsRecheck && call.effect() == SignalEffect.CONCERN && !call.to().isEmpty() && call.namesClaim()) {
            return BY_EFFECT.get(SignalEffect.QUESTION).apply(call, finding);
        }
        return BY_EFFECT.get(call.effect()).apply(call, finding);
    }

    private static Verdict verdict(String signal, String content, SignalCall call) {
        var meta = new HashMap<String, Object>();
        putIfPresent(meta, FIELD_EVIDENCE, call.evidence());
        putIfPresent(meta, FIELD_CLAIM, call.claim());
        return new Verdict(signal, content, meta);
    }
}

// A plain question has the QUESTION effect: BY_EFFECT hands it to the same verdict without a claim.
