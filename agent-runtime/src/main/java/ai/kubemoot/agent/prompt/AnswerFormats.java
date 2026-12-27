package ai.kubemoot.agent.prompt;

import com.fasterxml.jackson.databind.JsonNode;
import java.util.List;

/**
 * The fields of a model's JSON answer that code reads, by answer format: the protocol facts. The
 * shape of each answer is the JSON Schema file the operator writes beside the prompts (for example
 * advisory.schema.json), which a prompt engineer may extend with optional fields; a field listed
 * here stays required in every layer's schema, which the PromptModule webhook enforces.
 *
 * <p>The claims block is read by SourcedClaims alone, so its fields are not listed here (claims-resolved-by-code).
 *
 * <p>The check is a field check in code, not a validation against the schema file: a JSON Schema
 * library is a test dependency only, because it has not been shown to run in the GraalVM native image.
 */
public final class AnswerFormats {

    /** The advisory answer: technologies, layers and wisdom. */
    public static final List<String> ADVISORY = List.of("technologies", "layers", "wisdom");

    /** The combined selection and brief answer. The skills field is optional. */
    public static final List<String> SUBCOMMITTEE_SELECTION = List.of("selected", "brief", "memberTasks", "technologies");

    /** The triage answer: the agents picked. Each agent names itself. */
    public static final List<String> TRIAGE = List.of("agents");

    /** What each agent of a triage answer carries. */
    public static final List<String> TRIAGE_AGENT = List.of("name");

    /** The reading decision: the tasks, possibly none. */
    public static final List<String> READING = List.of("readings");

    private AnswerFormats() {
    }

    /** The required fields the answer lacks, in the order of {@code required}; empty when it is complete. */
    public static List<String> missing(JsonNode answer, List<String> required) {
        if (answer == null || !answer.isObject()) {
            return required;
        }
        return required.stream().filter(field -> !answer.has(field)).toList();
    }
}
