package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.OfferedTool;
import ai.kubemoot.agent.chat.TextCut;
import ai.kubemoot.agent.chat.TurnContribution;
import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.prompt.PromptFiles;
import com.fasterxml.jackson.databind.ObjectMapper;
import dev.langchain4j.agent.tool.ToolExecutionRequest;
import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.model.chat.request.json.JsonArraySchema;
import dev.langchain4j.model.chat.request.json.JsonObjectSchema;
import java.io.IOException;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Set;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * The built-in {@code brief_again} tool the coordinator is offered with its synthesis: the model decides
 * whether to call it. A call is taken when it asks at least one agent of the crew for something; its words
 * are the sections of second-brief.md. One tool holds the asks of one call of the model.
 */
final class SecondBriefTool implements OfferedTool {

    static final String NAME = "brief_again";
    private static final String ARGUMENT = "asks";
    private static final int MAX_CHARS = 2000;
    private static final Logger log = LoggerFactory.getLogger(SecondBriefTool.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private final Set<String> agents;
    private final Map<String, SecondBriefState.Ask> taken = new LinkedHashMap<>();

    /** {@code agents} are the ones a second brief may go to. */
    SecondBriefTool(Set<String> agents) {
        this.agents = agents;
    }

    /** What was asked, one ask for each agent; empty when the model did not call the tool. */
    List<SecondBriefState.Ask> asks() {
        return List.copyOf(taken.values());
    }

    @Override
    public ToolSpecification spec() {
        var names = String.join(", ", agents);
        var ask = JsonObjectSchema.builder()
                .addStringProperty("agent", words("agent", Map.of("agents", names)))
                .addStringProperty("task", words("task-argument", Map.of()))
                .addStringProperty("shown", words("shown", Map.of()))
                .addStringProperty("missing", words("missing", Map.of()))
                .required("agent", "task")
                .build();
        return ToolSpecification.builder()
                .name(NAME)
                .description(words("description", Map.of("agents", names)))
                .parameters(JsonObjectSchema.builder()
                        .addProperty(ARGUMENT, JsonArraySchema.builder().items(ask).build())
                        .required(ARGUMENT)
                        .build())
                .build();
    }

    @Override
    public Optional<String> take(List<ToolExecutionRequest> calls) {
        calls.stream().filter(c -> NAME.equals(c.name())).forEach(c -> read(c.arguments()));
        return taken.isEmpty()
                ? Optional.of(words("refused", Map.of("agents", String.join(", ", agents))))
                : Optional.empty();
    }

    private void read(String arguments) {
        try {
            var listed = MAPPER.readTree(arguments == null || arguments.isBlank() ? "{}" : arguments).path(ARGUMENT);
            SecondBriefState.read(listed).stream()
                    .filter(a -> agents.contains(a.agent()) && !a.task().isEmpty())
                    .forEach(a -> taken.putIfAbsent(a.agent(), bounded(a)));
        } catch (IOException e) {
            log.warn("A second brief's arguments could not be read: {}", LogContent.reason(e));
        }
    }

    private static SecondBriefState.Ask bounded(SecondBriefState.Ask a) {
        return new SecondBriefState.Ask(a.agent(), TextCut.truncate(a.task(), MAX_CHARS),
                TextCut.truncate(a.shown(), MAX_CHARS), TextCut.truncate(a.missing(), MAX_CHARS));
    }

    /** The message that gives {@code ask}'s agent its second brief. */
    static String briefText(String question, SecondBriefState.Ask ask) {
        var values = new ArrayList<>(List.of(question, ask.task(), ask.shown(), ask.missing()));
        values.replaceAll(SecondBriefTool::oneLine);
        return words("brief", Map.of("query", values.get(0), "task", values.get(1), "shown", values.get(2),
                "missing", values.get(3)));
    }

    /** What the synthesis is told about the second brief: each ask, and whether its agent reported. */
    static String context(SecondBriefState state) {
        var out = new StringBuilder();
        for (var ask : state.asks()) {
            var values = Map.of("agent", ask.agent(), "task", oneLine(ask.task()), "missing", oneLine(ask.missing()));
            out.append("  - ").append(words("asked-again", values)).append(' ')
                    .append(words(state.reported(ask.agent()) ? "reported" : "nothing-back", values)).append('\n');
        }
        return out.toString();
    }

    private static String oneLine(String text) {
        return text == null ? "" : TurnContribution.defused(text).replaceAll("\\s++", " ").strip();
    }

    private static String words(String section, Map<String, String> values) {
        return PromptFiles.render(SecondBrief.FILE, section, values);
    }
}
