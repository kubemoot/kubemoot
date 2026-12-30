package ai.kubemoot.agent.nats;

final class DiscussionFacts {

    static boolean onlyWithoutFindings(List<Message> thread) {
        return thread.size() > 2 && statements(thread).findAny().isPresent()
                && !holdsFacts(thread)
                && thread.stream().noneMatch(m -> OTHER_FINDING_TYPES.contains(m.type()));
    }
}
