package ai.kubemoot.agent.nats;

final class ReadingOrder {

    static List<ReadingTask> startable(Collection<ReadingTask> open, Set<String> sent) {
        var busy = new HashSet<String>();
        return open.stream().filter(t -> !sent.contains(t.id()) && busy.add(t.reader())).toList();
    }
}
