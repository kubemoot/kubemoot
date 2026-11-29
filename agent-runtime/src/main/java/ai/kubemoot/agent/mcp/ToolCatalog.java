package ai.kubemoot.agent.mcp;

import ai.kubemoot.agent.gateway.GatewayClient;

import java.util.ArrayList;
import java.util.Collection;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Set;
import java.util.TreeSet;

/**
 * The tools an agent is given, from what the gateway offers and what the agent declares.
 *
 * <p>Every tool is keyed by its {@link ToolRef} (server and name). The model sees the bare name,
 * except when two of the agent's visible tools share one name: then each is given
 * {@code server__name}, and only those. A bare {@code enabledTools} entry that two or more servers
 * offer is ambiguous: it is not offered and is reported, never resolved by picking a server. An
 * entry written {@code server/tool} names its server and is never ambiguous.
 */
final class ToolCatalog {

    /** A tool the model can call: the name it sees and the server and tool the call goes to. */
    record Exposed(String modelName, ToolRef ref, GatewayClient.ToolInfo info) {}

    private final Map<String, Exposed> byModelName;
    private final Map<String, List<String>> ambiguous;

    private ToolCatalog(Map<String, Exposed> byModelName, Map<String, List<String>> ambiguous) {
        this.byModelName = byModelName;
        this.ambiguous = ambiguous;
    }

    static ToolCatalog build(Collection<GatewayClient.ToolInfo> offered, List<String> enabled,
                             List<String> disabled) {
        var ambiguous = ambiguousEntries(offered, enabled);
        var visible = new ArrayList<GatewayClient.ToolInfo>();
        for (var tool : offered) {
            var ref = refOf(tool);
            if (isEnabled(ref, enabled, ambiguous.keySet()) && !isDisabled(ref, disabled)) {
                visible.add(tool);
            }
        }
        return new ToolCatalog(modelNames(visible), ambiguous);
    }

    static ToolRef refOf(GatewayClient.ToolInfo tool) {
        return new ToolRef(tool.server(), tool.name());
    }

    /** The tools the model is given, by the name it sees. */
    Map<String, Exposed> exposed() {
        return byModelName;
    }

    Optional<Exposed> find(String modelName) {
        return Optional.ofNullable(byModelName.get(modelName));
    }

    /** Bare declared entries that several servers offer, with those servers; none of them is offered. */
    Map<String, List<String>> ambiguous() {
        return ambiguous;
    }

    /** Each declared form that names a tool the model is given: its bare name and its {@code server/tool}. */
    Set<String> declarations() {
        var out = new LinkedHashSet<String>();
        for (var e : byModelName.values()) {
            out.add(e.ref().name());
            if (e.ref().hasServer()) {
                out.add(e.ref().qualified());
            }
        }
        return out;
    }

    private static Map<String, List<String>> ambiguousEntries(Collection<GatewayClient.ToolInfo> offered,
                                                               List<String> enabled) {
        var out = new LinkedHashMap<String, List<String>>();
        for (var entry : enabled) {
            if (ToolRef.parseDeclared(entry).isPresent()) {
                continue;
            }
            var servers = new TreeSet<String>();
            offered.stream().filter(t -> t.name().equals(entry)).forEach(t -> servers.add(t.server()));
            if (servers.size() > 1) {
                out.put(entry, List.copyOf(servers));
            }
        }
        return out;
    }

    private static boolean isEnabled(ToolRef ref, List<String> enabled, Set<String> ambiguousEntries) {
        if (enabled.isEmpty()) {
            return true;
        }
        return enabled.stream().anyMatch(entry -> ToolRef.parseDeclared(entry)
                .map(declared -> declared.equals(ref))
                .orElseGet(() -> entry.equals(ref.name()) && !ambiguousEntries.contains(entry)));
    }

    private static boolean isDisabled(ToolRef ref, List<String> disabled) {
        return disabled.stream().anyMatch(entry -> ToolRef.parseDeclared(entry)
                .map(declared -> declared.equals(ref))
                .orElseGet(() -> entry.equals(ref.name())));
    }

    /** Bare names, except {@code server__name} for the names two or more visible servers share. */
    private static Map<String, Exposed> modelNames(List<GatewayClient.ToolInfo> visible) {
        var serversByName = new LinkedHashMap<String, Set<String>>();
        for (var tool : visible) {
            serversByName.computeIfAbsent(tool.name(), n -> new TreeSet<>()).add(tool.server());
        }
        var out = new LinkedHashMap<String, Exposed>();
        for (var tool : visible) {
            var ref = refOf(tool);
            boolean shared = serversByName.get(tool.name()).size() > 1 && ref.hasServer();
            String modelName = shared ? ref.prefixed() : ref.name();
            out.putIfAbsent(modelName, new Exposed(modelName, ref, tool));
        }
        return out;
    }
}
