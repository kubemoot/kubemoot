package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;

import java.io.IOException;
import java.util.ArrayList;
import java.util.List;
import java.util.Optional;

/**
 * Decides, from the discussion and not from a keyword, whether to ask for help and which kind. The model is given the
 * role below (what each kind is for and when it fits) and what the catalog offers, and answers with one JSON object.
 * Whatever it names is checked against the catalog and the archetype's scope, so a plan can only ask for what exists
 * and what the archetype allows. The role is in ADL form, the way the crew's own prompts are; it lives here as the
 * safety net for a coordinator whose crew supplies no recruitment role of its own.
 */
final class RecruitPlanner {

    /** What the coordinator asks for. */
    record Plan(RecruitPolicy.Scope scope, List<String> templates, String definition, String purpose, String brief,
                boolean crewOnlyMemory) {}

    /** One model call: a system prompt and a user prompt in, the answer text out. */
    @FunctionalInterface
    interface Llm {
        String complete(String system, String prompt);
    }

    static final String ROLE = """
            DEFINE ROLE recruitment
            DESCRIPTION You decide whether the table needs help beyond the agents it has, and which kind
            ASSERT help is one of three kinds: a SEAT, an INDEPENDENT crew, or nothing
            WHEN the discussion shows a skill nobody at the table has THEN ask for a seat: name the template whose description fits, and say in one sentence what is needed
            WHEN the table may be anchored on its own view, or the question deserves a check the table did not shape THEN ask for an independent crew: name the crew definition, and write the brief
            ASSERT the brief holds the task and the material the other crew needs, and never the table's conclusion; the other crew has no memory of this discussion
            WHEN the table can answer with what it has THEN ask for nothing: most questions need no help
            NEVER invent a name: a seat names a template of the catalog, an independent crew names a definition of the catalog
            NEVER put the question, the brief or a person in the purpose: the purpose is one sentence about what the help is for
            OUTPUT one JSON object and nothing else: {"ask": false} or {"ask": true, "scope": "agent" or "crew", "templates": [names], "definition": "name", "purpose": "one sentence", "brief": "for a crew only", "memory": "moot" or "crew-only"}
            """;

    private final ObjectMapper mapper;
    private final Llm llm;

    RecruitPlanner(ObjectMapper mapper, Llm llm) {
        this.mapper = mapper;
        this.llm = llm;
    }

    /** The plan for what the discussion shows, or empty when no help is asked for or the answer cannot be used. */
    Optional<Plan> plan(RecruitPolicy policy, RecruitCatalog catalog, String question, String finding) {
        if (!policy.mayAsk() || catalog.isEmpty()) {
            return Optional.empty();
        }
        String answer;
        try {
            answer = llm.complete(ROLE, prompt(policy, catalog, question, finding));
        } catch (RuntimeException e) {
            return Optional.empty();
        }
        return parse(policy, catalog, answer);
    }

    private static String prompt(RecruitPolicy policy, RecruitCatalog catalog, String question, String finding) {
        StringBuilder b = new StringBuilder();
        b.append("The person asked:\n").append(question == null ? "" : question).append("\n\n");
        b.append("A member of the table raised this:\n").append(finding == null ? "" : finding).append("\n\n");
        if (policy.allows(RecruitPolicy.Scope.AGENT)) {
            b.append("Templates you may seat (scope agent):\n");
            catalog.templates().forEach(o -> b.append("- ").append(o.name()).append(": ").append(o.description()).append('\n'));
        }
        if (policy.allows(RecruitPolicy.Scope.CREW)) {
            b.append("Crews you may brief (scope crew):\n");
            catalog.definitions().forEach(o -> b.append("- ").append(o.name()).append(": ").append(o.description()).append('\n'));
        }
        return b.toString();
    }

    private Optional<Plan> parse(RecruitPolicy policy, RecruitCatalog catalog, String answer) {
        JsonNode n = json(answer);
        if (n == null || !n.path("ask").asBoolean(false)) {
            return Optional.empty();
        }
        String purpose = n.path("purpose").asText("").strip();
        if (purpose.isEmpty() || purpose.length() > RecruitRequest.MAX_PURPOSE) {
            return Optional.empty();
        }
        String scope = n.path("scope").asText("");
        if ("agent".equals(scope) && policy.allows(RecruitPolicy.Scope.AGENT)) {
            return seat(catalog, n, purpose);
        }
        if ("crew".equals(scope) && policy.allows(RecruitPolicy.Scope.CREW)) {
            return subcrew(catalog, n, purpose);
        }
        return Optional.empty();
    }

    private static Optional<Plan> seat(RecruitCatalog catalog, JsonNode n, String purpose) {
        List<String> templates = new ArrayList<>();
        n.path("templates").forEach(t -> templates.add(t.asText("")));
        boolean valid = !templates.isEmpty() && templates.size() <= RecruitRequest.MAX_TEMPLATES
                && templates.stream().allMatch(catalog::hasTemplate);
        return valid ? Optional.of(new Plan(RecruitPolicy.Scope.AGENT, List.copyOf(templates), "", purpose, "", false))
                : Optional.empty();
    }

    private static Optional<Plan> subcrew(RecruitCatalog catalog, JsonNode n, String purpose) {
        String definition = n.path("definition").asText("");
        String brief = n.path("brief").asText("").strip();
        if (!catalog.hasDefinition(definition) || brief.isEmpty()) {
            return Optional.empty();
        }
        return Optional.of(new Plan(RecruitPolicy.Scope.CREW, List.of(), definition, purpose, brief,
                "crew-only".equals(n.path("memory").asText(""))));
    }

    /** The first JSON object in the answer, since a model may wrap it; null when there is none. */
    private JsonNode json(String answer) {
        if (answer == null) {
            return null;
        }
        int start = answer.indexOf('{');
        int end = answer.lastIndexOf('}');
        if (start < 0 || end <= start) {
            return null;
        }
        try {
            return mapper.readTree(answer.substring(start, end + 1));
        } catch (IOException e) {
            return null;
        }
    }
}
