package ai.kubemoot.agent.nats;

final class SignalVerdicts {

    static Verdict of(SignalCall call, Finding finding, boolean terminal, boolean startsRecheck) {
        if (call.statement().contains("contradicts")) {
            return BY_EFFECT.get(SignalEffect.QUESTION).apply(call, finding);
        }
        if (startsRecheck && call.effect() == SignalEffect.CONCERN && !call.to().isEmpty() && namesDoubt(call.doubted(), call.contradiction())) {
            return BY_EFFECT.get(SignalEffect.QUESTION).apply(call, finding);
        }
        return BY_EFFECT.get(call.effect()).apply(call, finding);
    }

    private static Verdict verdict(String signal, String content, SignalCall call) {
        var meta = new HashMap<String, Object>();
        putIfPresent(meta, FIELD_DOUBTED, call.doubted());
        putIfPresent(meta, FIELD_CONTRADICTION, call.contradiction());
        return new Verdict(signal, content, meta);
    }
}
