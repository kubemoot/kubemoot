package ai.kubemoot.agent.nats;

final class UnreadResults {

    static List<UnreadResult> received(JsonNode message, String sender) {
        var accepted = new ArrayList<UnreadResult>();
        for (JsonNode node : message.path("metadata").path(UnreadResult.METADATA_KEY)) {
            entry(node, sender).ifPresent(accepted::add);
        }
        return List.copyOf(accepted);
    }

    private static Optional<UnreadResult> entry(JsonNode node, String sender) {
        String key = text(node, UnreadResult.KEY, UnreadResult.MAX_KEY_CHARS);
        String tool = text(node, UnreadResult.TOOL, UnreadResult.MAX_TOOL_CHARS);
        if (tool.isEmpty() || !ownKey(key, sender)) {
            return Optional.empty();
        }
        return Optional.of(new UnreadResult(key, tool, node.path(UnreadResult.BYTES).asLong(), -1));
    }

    private static boolean ownKey(String key, String sender) {
        return key.startsWith(sender + "/");
    }

    static String view(List<MessageRecord> messages, Supplier<StoredResults.Source> stored,
                       Set<String> shownWhole, Set<String> readKeys) {
        var groups = unread(messages, stored, shownWhole, readKeys);
        return groups.isEmpty() ? "" : render(groups);
    }

    private static List<Unread> groups(Set<String> listed, Set<String> shownWhole, Set<String> readKeys,
                                       StoredResults.Source source) {
        var held = new LinkedHashMap<String, ThreadCatalog.Entry>();
        source.calls().forEach(c -> held.put(c.relativeKey(source.prefix()), c));
        var keys = new LinkedHashMap<Group, List<String>>();
        for (String key : listed) {
            var call = held.get(key);
            if (key.isEmpty()) {
                log.warn("Dropped the unread result '{}': the thread holds no stored result under it", forLog(key));
            } else {
                keys.computeIfAbsent(new Group(call.agent(), call.tool()), g -> new ArrayList<>()).add(key);
            }
        }
        return unreadOf(keys);
    }
}
