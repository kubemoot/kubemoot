package kubemoot.ai.mcpgateway.authz;

import com.fasterxml.jackson.databind.JsonNode;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;

/**
 * The callers this gateway serves: each agent ServiceAccount of its crews, with the agents' tool
 * lists. The operator derives the registry from the Agent and Crew resources and replaces it
 * whole on every change ({@code PUT /admin/callers}), so an edit of a tool list takes effect with
 * no restart. Until the first registry arrives the gateway knows no caller and refuses every call.
 * It is parsed with {@code readTree}: no reflection, safe in a native image.
 */
public class CallerRegistry {

    private volatile Map<String, Caller> callers;

    /** True once a registry has been received. */
    public boolean ready() {
        return callers != null;
    }

    /** The registered caller for a verified account, empty when the account is not an agent of a crew served here. */
    public Optional<Caller> lookup(String namespace, String serviceAccount) {
        Map<String, Caller> current = callers;
        return current == null ? Optional.empty() : Optional.ofNullable(current.get(Caller.userName(namespace, serviceAccount)));
    }

    /** The number of callers held, 0 before the first registry. */
    public int size() {
        Map<String, Caller> current = callers;
        return current == null ? 0 : current.size();
    }

    /**
     * Replaces the registry with the one in {@code body}. A body that does not parse leaves the
     * registry as it was.
     *
     * @throws IllegalArgumentException with what is wrong with the body
     */
    public void replace(JsonNode body) {
        callers = parse(body);
    }

    static Map<String, Caller> parse(JsonNode body) {
        JsonNode list = body == null ? null : body.get("callers");
        if (list == null || !list.isArray()) {
            throw new IllegalArgumentException("the body needs a callers array");
        }
        Map<String, Caller> parsed = new HashMap<>();
        for (JsonNode node : list) {
            Caller caller = parseCaller(node);
            if (parsed.put(caller.userName(), caller) != null) {
                throw new IllegalArgumentException(caller.userName() + " is listed twice");
            }
        }
        return Map.copyOf(parsed);
    }

    private static Caller parseCaller(JsonNode node) {
        String namespace = text(node, "namespace");
        String account = text(node, "serviceAccount");
        if (namespace.isEmpty() || account.isEmpty()) {
            throw new IllegalArgumentException("a caller needs a namespace and a serviceAccount");
        }
        JsonNode agents = node.get("agents");
        if (agents == null || !agents.isArray() || agents.isEmpty()) {
            throw new IllegalArgumentException(account + " needs at least one agent");
        }
        List<Caller.ToolLists> lists = new ArrayList<>();
        for (JsonNode agent : agents) {
            lists.add(new Caller.ToolLists(strings(agent, "enabledTools"), strings(agent, "disabledTools")));
        }
        return new Caller(namespace, account, text(node, "crew"), lists);
    }

    private static String text(JsonNode node, String field) {
        JsonNode value = node.get(field);
        if (value == null || value.isNull()) {
            return "";
        }
        if (!value.isTextual()) {
            throw new IllegalArgumentException(field + " must be a string");
        }
        return value.asText();
    }

    private static List<String> strings(JsonNode node, String field) {
        JsonNode value = node.get(field);
        List<String> out = new ArrayList<>();
        if (value == null || value.isNull()) {
            return out;
        }
        if (!value.isArray()) {
            throw new IllegalArgumentException(field + " must be an array of strings");
        }
        for (JsonNode item : value) {
            if (!item.isTextual() || item.asText().isBlank()) {
                throw new IllegalArgumentException(field + " must hold only non-empty strings");
            }
            out.add(item.asText());
        }
        return out;
    }
}
