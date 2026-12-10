package ai.kubemoot.agent.signal;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.model.chat.request.json.JsonArraySchema;
import dev.langchain4j.model.chat.request.json.JsonObjectSchema;
import dev.langchain4j.model.chat.request.json.JsonStringSchema;

import java.io.IOException;
import java.util.ArrayList;
import java.util.List;

/**
 * The built-in {@code signal} tool: how an agent records its verdict in a discussion. Its schema
 * is generated from the archetype's declared kinds, so the archetype, not a prompt and not the
 * runtime, defines what an agent can say. The agent's reply text stays its finding; the call is
 * its verdict.
 */
public final class SignalTool {

    /** The tool's name, as the model calls it. */
    public static final String NAME = "signal";

    static final String KIND = "kind";
    static final String TO = "to";
    static final String STATEMENT = "statement";
    static final String REASON = "reason";
    static final String EVIDENCE = "evidence";
    static final String DOUBTED = "doubted";
    static final String CONTRADICTION = "contradiction";
    static final String DOMAINS = "domains";

    /** The most domains kept on one call. */
    static final int MAX_DOMAINS = 5;

    /** The most characters kept of any one argument. */
    static final int MAX_ARGUMENT_CHARS = 2000;

    private static final ObjectMapper MAPPER = new ObjectMapper();

    private final DeclaredSignals signals;
    private final ToolSpecification spec;

    public SignalTool(DeclaredSignals signals) {
        this.signals = signals;
        this.spec = buildSpec(signals);
    }

    /** The tool as it is offered to the model. */
    public ToolSpecification spec() {
        return spec;
    }

    /** What one call did: the text the model is answered with, and the verdict when the call was valid. */
    public record Outcome(String response, SignalCall call) {
        public boolean recorded() {
            return call != null;
        }
    }

    /**
     * Reads one call's arguments. A call with an undeclared kind, or an addressed kind without
     * {@code to}, is answered with what to fix and records nothing, so the model can call again.
     */
    public Outcome accept(String arguments) {
        JsonNode args = parse(arguments);
        String kind = arg(args, KIND);
        DeclaredSignal declared = signals.find(kind);
        if (declared == null) {
            return new Outcome(error("kind must be one of " + names() + ", not '" + kind + "'"), null);
        }
        String to = arg(args, TO);
        if (declared.addressed() && to.isEmpty() && declared.effect() != SignalEffect.CONCERN) {
            return new Outcome(error("a " + kind + " is said to one agent: name it in " + TO), null);
        }
        var call = new SignalCall(kind, declared.addressed() ? to : "", arg(args, STATEMENT), arg(args, REASON),
                arg(args, EVIDENCE), declared.effect().namesDomains() ? domains(args) : List.of(),
                arg(args, DOUBTED), arg(args, CONTRADICTION));
        return new Outcome(confirmation(call), call);
    }

    private static String confirmation(SignalCall call) {
        var answer = MAPPER.createObjectNode().put("recorded", call.kind());
        if (call.effect() == SignalEffect.QUESTION) {
            answer.put(TO, call.to()).put("next", "the agent rechecks and answers; you are then asked to signal again");
        } else {
            answer.put("next", "your verdict is recorded; do not signal again, write your answer now");
        }
        return answer.toString();
    }

    private static String error(String message) {
        return MAPPER.createObjectNode().put("error", message).toString();
    }

    private static JsonNode parse(String arguments) {
        try {
            JsonNode node = arguments == null || arguments.isBlank() ? null : MAPPER.readTree(arguments);
            return node == null ? MAPPER.createObjectNode() : node;
        } catch (IOException e) {
            return MAPPER.createObjectNode();
        }
    }

    private static String arg(JsonNode args, String field) {
        return cut(args.path(field).asText("").strip());
    }

    /** The domains the call names, each stripped and cut like any argument, at most {@link #MAX_DOMAINS}. */
    private static List<String> domains(JsonNode args) {
        var names = new ArrayList<String>();
        JsonNode array = args.path(DOMAINS);
        if (array.isArray()) {
            array.forEach(n -> names.add(n.asText("").strip()));
        }
        return names.stream().filter(d -> !d.isEmpty()).map(SignalTool::cut).limit(MAX_DOMAINS).toList();
    }

    /** {@code value} kept to {@link #MAX_ARGUMENT_CHARS}. */
    private static String cut(String value) {
        return value.length() > MAX_ARGUMENT_CHARS ? value.substring(0, MAX_ARGUMENT_CHARS) : value;
    }

    private String names() {
        return String.join(", ", signals.all().stream().map(DeclaredSignal::name).toList());
    }

    /** What {@code to} says: required for the kinds that must name an agent, optional for the kinds that may. */
    private static String toDescription(List<String> required, List<String> optional, List<String> rechecking) {
        var text = new StringBuilder("The agent the signal is said to, by name.");
        if (!required.isEmpty()) {
            text.append(" Required for: ").append(String.join(", ", required)).append('.');
        }
        if (!rechecking.isEmpty()) {
            text.append(" For ").append(String.join(", ", rechecking))
                    .append(", name the agent whose claim you doubt, and it is asked to recheck it.");
        }
        if (!optional.isEmpty()) {
            text.append(" For ").append(String.join(", ", optional))
                    .append(", you may name the agent whose claim you doubt.");
        }
        return text.toString();
    }

    /** A concern may name an agent; any other addressed kind must. A kind that starts a recheck says the agent is asked. */
    private static void sortAddressed(DeclaredSignal s, List<String> required, List<String> optional,
                                      List<String> rechecking) {
        if (s.effect() != SignalEffect.CONCERN) {
            required.add(s.name());
        } else {
            (s.startsRecheck() ? rechecking : optional).add(s.name());
        }
    }

    private static ToolSpecification buildSpec(DeclaredSignals signals) {
        List<String> kinds = new ArrayList<>();
        List<String> addressed = new ArrayList<>();
        List<String> named = new ArrayList<>();
        List<String> rechecking = new ArrayList<>();
        var description = new StringBuilder("Record your verdict on the discussion. Call it when your work is done, "
                + "with the kind that fits; your reply text stays your finding. Kinds:");
        for (DeclaredSignal s : signals.all()) {
            kinds.add(s.name());
            if (s.addressed()) {
                sortAddressed(s, addressed, named, rechecking);
            }
            description.append("\n- ").append(s.name()).append(": ").append(s.meaning());
        }
        var parameters = JsonObjectSchema.builder()
                .addEnumProperty(KIND, kinds, "The kind of verdict, one of the kinds above.")
                .addStringProperty(STATEMENT, "The claim, doubt or question, in a sentence or two.")
                .addStringProperty(REASON, "Why, from your results.")
                .addStringProperty(EVIDENCE, "Optional: a stored-result key, or a short quote from a result.")
                .addStringProperty(DOUBTED, "Only for a concern, which is a doubt about a claim in another agent's "
                        + "finding: the claim you doubt, quoted from the finding or in a sentence.")
                .addStringProperty(CONTRADICTION, "Only for a concern: what contradicts the claim you doubt, a "
                        + "stored-result key or a short quote. A concern that names the claim you doubt and what "
                        + "contradicts it asks the agent concerned to answer; any other concern is recorded as "
                        + "your note and wakes nobody.");
        List<String> touching = new ArrayList<>();
        for (DeclaredSignal s : signals.all()) {
            if (s.effect().namesDomains()) {
                touching.add(s.name());
            }
        }
        if (!touching.isEmpty()) {
            parameters.addProperty(DOMAINS, JsonArraySchema.builder()
                    .items(new JsonStringSchema())
                    .description("Optional, for " + String.join(", ", touching) + ": the domains your statement touches, "
                            + "in your own words, taken from the domain names the crew's resumes declare. An agent "
                            + "that owns a domain you name and has not weighed in is asked to answer it.")
                    .build());
        }
        if (!addressed.isEmpty() || !named.isEmpty() || !rechecking.isEmpty()) {
            parameters.addStringProperty(TO, toDescription(addressed, named, rechecking));
        }
        return ToolSpecification.builder()
                .name(NAME)
                .description(description.toString())
                .parameters(parameters.required(KIND, STATEMENT).build())
                .build();
    }
}
