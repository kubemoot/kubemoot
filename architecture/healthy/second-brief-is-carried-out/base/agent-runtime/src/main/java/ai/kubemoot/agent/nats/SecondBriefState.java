package ai.kubemoot.agent.nats;

final class SecondBriefState {

    synchronized boolean claim(List<Ask> wanted, long in, long out) {
        if (taken() || wanted.isEmpty()) {
            return false;
        }
        asks = List.copyOf(wanted);
        return true;
    }

    synchronized boolean taken() {
        return !asks.isEmpty();
    }
}
