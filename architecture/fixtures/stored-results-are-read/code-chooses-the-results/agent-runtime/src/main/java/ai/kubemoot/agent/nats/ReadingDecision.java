package ai.kubemoot.agent.nats;

final class ReadingDecision {

    static final String FILE = "reading.md";
    static final String MARKER = "[READING]";
    static final Pattern MARKER_LINE = Pattern.compile("(?m)^" + Pattern.quote(MARKER) + "[^\\n]*+$");
    static final int MAX_TASKS = 8;

    static String prompt(String query, List<UnreadResults.Unread> groups, String readers) {
        String lines = groups.stream().filter(g -> g.bytes() > 4096).map(ReadingDecision::line).collect(Collectors.joining("\n"));
        return PromptFiles.render(FILE, "decide", Map.of("query", query, "groups", lines, "readers", readers));
    }

    private static String line(UnreadResults.Unread group) {
        return PromptFiles.render(FILE, "group", Map.of("agent", group.agent(), "tool", group.tool(),
                "count", Integer.toString(group.count()), "bytes", Long.toString(group.bytes()),
                "pattern", group.pattern()));
    }

    static String taskText(String query, ReadingTask task) {
        return PromptFiles.render(FILE, "task", Map.of("query", query, "find", task.find(),
                "keys", String.join(", ", task.keys())));
    }

    static List<ReadingTask> tasks(JsonNode answer, Set<String> readers, List<UnreadResults.Unread> groups,
                                   int question) {
        var allowed = new LinkedHashSet<String>();
        groups.forEach(g -> {
            allowed.add(g.pattern());
            allowed.addAll(g.keys());
        });
        var tasks = new ArrayList<ReadingTask>();
        for (JsonNode entry : answer.path("readings")) {
            String reader = entry.path("reader").asText("");
            List<String> keys = keys(entry.path("keys"), allowed);
            if (readers.contains(reader) && !keys.isEmpty() && tasks.size() < MAX_TASKS) {
                tasks.add(new ReadingTask("reading-" + question, reader, keys, entry.path("find").asText("")));
            }
        }
        return tasks;
    }

    private static List<String> keys(JsonNode listed, Set<String> allowed) {
        return StreamSupport.stream(listed.spliterator(), false)
                .map(n -> n.asText(""))
                .filter(k -> allowed.contains(k))
                .toList();
    }
}
