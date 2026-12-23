package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Set;

/** The analysts of a crew, read from the crew's resumes. */
final class CrewAnalysts {

    private static final String ROLE_ANALYST = "analyst";

    private CrewAnalysts() {}

    /** The resumes of the crew's analysts that have a name, in resume order; the one parser of that list. */
    static List<JsonNode> analysts(JsonNode resumes) {
        var nodes = new ArrayList<JsonNode>();
        if (resumes != null && resumes.isArray()) {
            for (JsonNode node : resumes) {
                if (ROLE_ANALYST.equals(node.path("role").asText("")) && !node.path("name").asText("").isEmpty()) {
                    nodes.add(node);
                }
            }
        }
        return nodes;
    }

    /** The candidates, in order, without the analysts that would get no turn. */
    static List<String> convenable(List<String> candidates, Set<String> idle) {
        return candidates.stream().filter(name -> !idle.contains(name)).toList();
    }

    /** The names in the crew's resumes without the ones in {@code excluded}. */
    static Set<String> namesExcept(JsonNode resumes, Set<String> excluded) {
        var names = new HashSet<String>();
        if (resumes != null) {
            resumes.forEach(node -> names.add(node.path("name").asText("")));
        }
        names.removeAll(excluded);
        return names;
    }
}
