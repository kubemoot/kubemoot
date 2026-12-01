package kubemoot.ai.mcpgateway.model;

import com.fasterxml.jackson.annotation.JsonCreator;
import com.fasterxml.jackson.annotation.JsonProperty;

import java.util.Collection;
import java.util.List;

/**
 * What a person's connected account needs for one tool to be offered to them: every listed
 * scope must be among the scopes the person granted. It is for a server that lists every tool to
 * everyone and so cannot say who may use what; a server that answers per person needs none.
 *
 * @param tool   the tool's name as the server reports it
 * @param scopes the scopes the person's connection must have been granted, all of them
 */
public record ToolRequirement(String tool, List<String> scopes) {

    @JsonCreator
    public ToolRequirement(@JsonProperty("tool") String tool, @JsonProperty("scopes") List<String> scopes) {
        if (tool == null || tool.isBlank()) {
            throw new IllegalArgumentException("toolRequirements[].tool is required");
        }
        List<String> kept = scopes == null ? List.of() : scopes.stream().filter(s -> s != null && !s.isBlank()).toList();
        if (kept.isEmpty()) {
            throw new IllegalArgumentException("toolRequirements[].scopes needs at least one scope");
        }
        this.tool = tool.trim();
        this.scopes = List.copyOf(kept);
    }

    /** True when {@code granted} holds every required scope; a person with none granted meets none. */
    public boolean metBy(Collection<String> granted) {
        return granted != null && granted.containsAll(scopes);
    }
}
