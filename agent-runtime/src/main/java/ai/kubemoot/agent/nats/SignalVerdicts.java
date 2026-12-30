package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ToolOutcome;
import ai.kubemoot.agent.chat.TurnContribution;
import ai.kubemoot.agent.signal.SignalCall;
import ai.kubemoot.agent.signal.SignalEffect;

import java.util.EnumMap;
import java.util.HashMap;
import java.util.Map;
import java.util.function.BiFunction;

/**
 * How an agent's signal-tool verdict goes on the bus: the message type its kind is published
 * as, the content, and the metadata that names the call. The kind's effect comes from the
 * runtime's table ({@link SignalEffect}); each effect has one entry here. The agent's finding (what it
 * wrote beside its signal call, then its closing reply) rides along as the content, after the statement,
 * reason and evidence of the call (an agree, a concern, a block, a question).
 */
final class SignalVerdicts {

    /** The message type of a question to a named agent; not a terminal signal. */
    static final String MSG_QUESTION = "question";
    /** The message type of a declared kind the runtime has no phase logic for. */
    static final String MSG_DECLARED = "signal";

    static final String FIELD_KIND = "signalKind";
    static final String FIELD_TO = "signalTo";
    static final String FIELD_STATEMENT = "signalStatement";
    static final String FIELD_REASON = "signalReason";
    static final String FIELD_EVIDENCE = "signalEvidence";
    /** The claim of the finding a concern doubts; with the evidence that contradicts it, it is what wakes another agent. */
    static final String FIELD_DOUBTED = "signalDoubted";
    /** What contradicts the doubted claim; with it, the doubt is what wakes another agent. */
    static final String FIELD_CONTRADICTION = "signalContradiction";
    /** On a concern or question: the domains it touches, in the agent's own words. */
    static final String FIELD_DOMAINS = "signalDomains";
    /** On a declared kind outside the runtime's table: whether the archetype says it ends the turn. */
    static final String FIELD_TERMINAL = "signalTerminal";

    /** The failure type a no-data verdict is published with: the same as a tooler's failed gather. */
    static final String GATHER_FAILED = "gather_failed";
    /**
     * The failure type of a no-data verdict whose agent's sources provably answered (see
     * {@link FailureBlame#sourcesAnswered}): it found nothing it could use, which is no outage.
     */
    static final String NO_USABLE_DATA = "no_usable_data";

    /** What is published for a verdict. */
    record Verdict(String signal, String content, Map<String, Object> metadata) {}

    /**
     * The finding the verdict goes with: the agent's closing reply, the descriptions of its files, what its
     * tool calls came to (null when unknown), and what it wrote beside its signal call.
     */
    record Finding(String text, String files, ToolOutcome tools, String beside) {
        Finding(String text, String files, ToolOutcome tools) {
            this(text, files, tools, "");
        }

        Finding(String text, String files) {
            this(text, files, null);
        }

        String contribution() {
            return DiscussionSubscriber.contribution(TurnContribution.join(beside, text), files);
        }

        /**
         * The verdict's statement, then what the agent wrote beside its call: what a verdict that stands for no
         * finding posts, so a report written with it is not lost.
         */
        String aside(String stated) {
            return DiscussionSubscriber.contribution(TurnContribution.leading(TurnContribution.defused(stated), beside), "");
        }

        /** The verdict's statement, then the finding: what an agree, a concern, a block or a question posts. */
        String after(String words) {
            if (words.isEmpty()) {
                return contribution();
            }
            // the call's words are the model's own, so none may pose as a line of the runtime
            String stated = TurnContribution.defused(words);
            String said = TurnContribution.join(TurnContribution.unsaid(beside, stated), text);
            String body = said.isBlank() ? stated : stated + "\n\n" + said.strip();
            return DiscussionSubscriber.contribution(body, files);
        }
    }

    private static final Map<SignalEffect, BiFunction<SignalCall, Finding, Verdict>> BY_EFFECT =
            new EnumMap<>(SignalEffect.class);

    static {
        BY_EFFECT.put(SignalEffect.AGREE, (c, f) -> verdict(DiscussionSubscriber.SIGNAL_AGREE, f.after(c.stated()), c));
        BY_EFFECT.put(SignalEffect.CONCERN, (c, f) -> verdict(DiscussionSubscriber.SIGNAL_CONCERN, f.after(c.stated()), c));
        BY_EFFECT.put(SignalEffect.BLOCK, (c, f) -> verdict(DiscussionSubscriber.SIGNAL_BLOCK, f.after(c.stated()), c));
        BY_EFFECT.put(SignalEffect.QUESTION, (c, f) -> verdict(MSG_QUESTION, f.after(c.stated()), c));
        BY_EFFECT.put(SignalEffect.STAND_ASIDE, (c, f) -> verdict(DiscussionSubscriber.SIGNAL_STAND_ASIDE, f.aside(c.stated()), c));
        BY_EFFECT.put(SignalEffect.TOOL_GAP, (c, f) -> verdict(DiscussionSubscriber.SIGNAL_CONCERN, f.aside(c.stated()), c));
        BY_EFFECT.put(SignalEffect.NO_DATA, SignalVerdicts::noData);
        BY_EFFECT.put(SignalEffect.DECLARED, SignalVerdicts::declared);
    }

    /**
     * The statement of an agree that carries neither reason nor evidence, read from a published message's
     * metadata; empty otherwise. The statement is the verdict, so a contribution that holds nothing
     * beside it has no findings.
     */
    static String loneStatement(String type, com.fasterxml.jackson.databind.JsonNode meta) {
        boolean lone = DiscussionSubscriber.SIGNAL_AGREE.equals(type) && meta != null
                && meta.path(FIELD_REASON).asText("").isEmpty() && meta.path(FIELD_EVIDENCE).asText("").isEmpty();
        return lone ? meta.path(FIELD_STATEMENT).asText("") : "";
    }

    private SignalVerdicts() {
    }

    /**
     * The one rule for a concern that may wake another agent: it names a claim of the finding it doubts and the
     * evidence that contradicts it. Read from the structured fields, never from the concern's text.
     */
    static boolean namesDoubt(String doubted, String contradiction) {
        return doubted != null && !doubted.isBlank() && contradiction != null && !contradiction.isBlank();
    }

    /** {@link #namesDoubt(String, String)} for the metadata of a published signal (signalDoubted and signalContradiction). */
    static boolean namesDoubt(com.fasterxml.jackson.databind.JsonNode meta) {
        return meta != null && namesDoubt(meta.path(FIELD_DOUBTED).asText(""), meta.path(FIELD_CONTRADICTION).asText(""));
    }

    /** The message for {@code call} with {@code finding}; {@code terminal} is the archetype's flag for its kind. */
    static Verdict of(SignalCall call, Finding finding, boolean terminal) {
        return of(call, finding, terminal, false);
    }

    /**
     * As {@link #of(SignalCall, Finding, boolean)}; {@code startsRecheck} is the archetype's flag for
     * the kind: a concern that names an agent is then published as the question that asks that agent
     * to recheck. A concern naming no agent, or naming no claim of that agent's finding with the evidence
     * that contradicts it ({@link #namesDoubt(String, String)}), stays a concern.
     */
    static Verdict of(SignalCall call, Finding finding, boolean terminal, boolean startsRecheck) {
        if (startsRecheck && call.effect() == SignalEffect.CONCERN && !call.to().isEmpty() && namesDoubt(call.doubted(), call.contradiction())) {
            return BY_EFFECT.get(SignalEffect.QUESTION).apply(call, finding);
        }
        var verdict = BY_EFFECT.get(call.effect()).apply(call, finding);
        if (call.effect() == SignalEffect.DECLARED) {
            verdict.metadata().put(FIELD_TERMINAL, terminal);
        }
        return verdict;
    }

    /**
     * No data: a failure, with the agent's reason. It is a failed gather like a tooler's, unless the runtime's
     * record of the tool calls proves the sources answered.
     */
    private static Verdict noData(SignalCall call, Finding finding) {
        var verdict = verdict(DiscussionSubscriber.SIGNAL_FAILURE,
                finding.aside("No data: " + (call.stated().isEmpty() ? "the tools returned nothing usable" : call.stated())),
                call);
        var tools = finding.tools();
        boolean answered = FailureBlame.sourcesAnswered(tools);
        String error = tools == null ? "" : FailureBlame.evidenceOf(tools.errors());
        verdict.metadata().put(MetaKeys.FAILURE_TYPE, answered ? NO_USABLE_DATA : GATHER_FAILED);
        putIfPresent(verdict.metadata(), MetaKeys.LAST_ERROR, answered || !error.isEmpty() ? error : call.stated());
        return verdict;
    }

    private static Verdict declared(SignalCall call, Finding finding) {
        return verdict(MSG_DECLARED, finding.after(call.stated()), call);
    }

    private static Verdict verdict(String signal, String content, SignalCall call) {
        var meta = new HashMap<String, Object>();
        meta.put(FIELD_KIND, call.kind());
        putIfPresent(meta, FIELD_TO, call.to());
        // the coordinator quotes the statement to the table from here
        putIfPresent(meta, FIELD_STATEMENT, TurnContribution.defused(call.statement()));
        putIfPresent(meta, FIELD_REASON, call.reason());
        putIfPresent(meta, FIELD_EVIDENCE, call.evidence());
        putIfPresent(meta, FIELD_DOUBTED, call.doubted());
        putIfPresent(meta, FIELD_CONTRADICTION, call.contradiction());
        if (!call.domains().isEmpty()) {
            meta.put(FIELD_DOMAINS, call.domains());
        }
        return new Verdict(signal, content, meta);
    }

    private static void putIfPresent(Map<String, Object> meta, String key, String value) {
        if (value != null && !value.isEmpty()) {
            meta.put(key, value);
        }
    }
}
