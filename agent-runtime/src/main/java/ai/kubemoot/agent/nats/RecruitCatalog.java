package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;

import java.io.IOException;
import java.util.ArrayList;
import java.util.List;

/**
 * What the coordinator may ask for, as the operator wrote it beside the crew's resumes: the pool's templates (a seat)
 * and the namespace's other standing crews (an independent sub-crew), each with what its author said it is for. A name
 * here is a candidate: the operator still admits or refuses the request. Parsed with readTree only (GraalVM native).
 */
final class RecruitCatalog {

    /** One thing that can be asked for. */
    record Option(String name, String description) {}

    static final RecruitCatalog EMPTY = new RecruitCatalog(List.of(), List.of());

    private final List<Option> templates;
    private final List<Option> definitions;

    private RecruitCatalog(List<Option> templates, List<Option> definitions) {
        this.templates = templates;
        this.definitions = definitions;
    }

    /** The catalog a record holds; an unreadable or absent record is the empty catalog, which asks for nothing. */
    static RecruitCatalog parse(ObjectMapper mapper, String raw) {
        if (raw == null || raw.isBlank()) {
            return EMPTY;
        }
        try {
            JsonNode n = mapper.readTree(raw);
            return new RecruitCatalog(options(n.path("templates")), options(n.path("definitions")));
        } catch (IOException e) {
            return EMPTY;
        }
    }

    private static List<Option> options(JsonNode list) {
        List<Option> out = new ArrayList<>();
        list.forEach(o -> {
            String name = o.path("name").asText("");
            if (!name.isBlank()) {
                out.add(new Option(name, o.path("description").asText("")));
            }
        });
        return List.copyOf(out);
    }

    List<Option> templates() {
        return templates;
    }

    List<Option> definitions() {
        return definitions;
    }

    boolean isEmpty() {
        return templates.isEmpty() && definitions.isEmpty();
    }

    boolean hasTemplate(String name) {
        return templates.stream().anyMatch(o -> o.name().equals(name));
    }

    boolean hasDefinition(String name) {
        return definitions.stream().anyMatch(o -> o.name().equals(name));
    }
}
