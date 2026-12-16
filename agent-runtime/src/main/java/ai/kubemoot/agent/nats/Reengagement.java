package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;

import java.util.ArrayList;
import java.util.Collection;
import java.util.Comparator;
import java.util.List;
import java.util.Map;
import java.util.Set;

/**
 * Which agents the coordinator re-convenes when a concern names the domains it touches. A domain
 * has an owner when an agent declares it in its resume's {@code domains}; the same terms the review
 * convening compares ({@link ReviewConvening#termsByAgent}). Pure: no state, no bus.
 *
 * <p>The domains are named by the agent that raised the concern, in its own words, from the names
 * the resumes declare. Nothing here reads the concern's text.
 */
final class Reengagement {

    private Reengagement() {}

    /**
     * The owners of {@code named} domains, best match first (the most shared terms, then by name):
     * the agents among {@code candidates} whose declared domains share a term with a named domain.
     */
    static List<String> owners(JsonNode resumes, Collection<String> named, Collection<String> candidates) {
        if (named == null || named.isEmpty()) {
            return List.of();
        }
        var wanted = new java.util.TreeSet<String>();
        named.forEach(d -> wanted.addAll(ReviewConvening.tokens(d)));
        Map<String, Set<String>> terms = ReviewConvening.termsByAgent(resumes);
        var scored = new ArrayList<Map.Entry<String, Integer>>();
        for (String candidate : candidates) {
            int shared = (int) terms.getOrDefault(candidate, Set.of()).stream().filter(wanted::contains).count();
            if (shared > 0) {
                scored.add(Map.entry(candidate, shared));
            }
        }
        scored.sort(Map.Entry.<String, Integer>comparingByValue().reversed().thenComparing(Map.Entry.comparingByKey(
                Comparator.naturalOrder())));
        return scored.stream().map(Map.Entry::getKey).toList();
    }
}
