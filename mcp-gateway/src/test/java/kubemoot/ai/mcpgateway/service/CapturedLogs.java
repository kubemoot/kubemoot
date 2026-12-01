package kubemoot.ai.mcpgateway.service;

import ch.qos.logback.classic.spi.ILoggingEvent;
import ch.qos.logback.core.read.ListAppender;

import java.util.ArrayList;
import java.util.List;

/** Reads a test's captured log events safely while gateway threads may still be logging. */
final class CapturedLogs {

    private CapturedLogs() {
    }

    /**
     * A copy of the events the appender holds. Logback appends under the appender's own lock,
     * so copying under that lock never sees the list change mid-read.
     */
    static List<ILoggingEvent> events(ListAppender<ILoggingEvent> appender) {
        synchronized (appender) {
            return new ArrayList<>(appender.list);
        }
    }
}
