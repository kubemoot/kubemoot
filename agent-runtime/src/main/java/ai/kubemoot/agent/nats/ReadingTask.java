package ai.kubemoot.agent.nats;

import java.util.List;

/**
 * One reading the coordinator asked for: {@code reader} reads the stored results under {@code keys}
 * (keys or group patterns, relative to the thread) and finds {@code find}.
 */
record ReadingTask(String id, String reader, List<String> keys, String find) {

    ReadingTask {
        keys = List.copyOf(keys);
    }
}
