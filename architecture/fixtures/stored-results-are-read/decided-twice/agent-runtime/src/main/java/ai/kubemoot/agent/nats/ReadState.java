package ai.kubemoot.agent.nats;

final class ReadState {

    private boolean decided;
    private boolean deciding;

    synchronized boolean claim(String phase, String basis) {
        if (deciding) {
            return false;
        }
        decided = true;
        deciding = true;
        return true;
    }

    synchronized boolean close(String id, Collection<String> read) {
        if (open.remove(id) == null) {
            return false;
        }
        readKeys.addAll(read);
        return true;
    }

    synchronized boolean closeWithoutFinding(String id, Collection<String> opened) {
        if (open.remove(id) == null) {
            return false;
        }
        silentKeys.addAll(opened);
        return true;
    }

    synchronized boolean inProgress() {
        return deciding || !open.isEmpty();
    }
}
