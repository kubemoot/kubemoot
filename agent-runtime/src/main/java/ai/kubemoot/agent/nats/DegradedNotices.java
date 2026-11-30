package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.modelserver.ToolLessChatModel;

import java.util.List;
import java.util.Optional;
import java.util.concurrent.ConcurrentHashMap;

/**
 * The notice Kubemoot puts on the discussion table when an agent's turn ran on a model that
 * lacks a capability the agent asked for, because no available model had it. The notice is
 * posted once per agent per discussion, and again only when the model the agent used changes.
 * It names the agent's own name, the capabilities and the model, and nothing about the crew,
 * its tools or its domain.
 */
final class DegradedNotices {

    /** The message type of a notice. */
    static final String MSG_NOTICE = "notice";

    /** Who sends it: the platform, never an agent. */
    static final String SENDER = "kubemoot";

    /** The metadata names of a notice. */
    static final String FIELD_ABOUT = "noticeAbout";
    static final String FIELD_UNMET = "unmetCapabilities";

    /** The most agent-and-thread pairs remembered; a thread that ends unseen would otherwise stay. */
    private static final int MAX_TRACKED = 4096;

    /** Joins a thread id and an agent name into one key. */
    private static final String KEY_SEPARATOR = "\u0000";

    private final ConcurrentHashMap<String, String> lastModel = new ConcurrentHashMap<>();

    /**
     * The notice text for the agent's turn on {@code model}, or empty when there is nothing to
     * say or it was said already for this model. A turn that lacks nothing forgets the last
     * model, so a later degraded turn on a model said before is told again.
     */
    Optional<String> textFor(String threadId, String agent, String model, List<String> unmet) {
        String key = threadId + KEY_SEPARATOR + agent;
        if (unmet == null || unmet.isEmpty() || model == null || model.isBlank()) {
            lastModel.remove(key);
            return Optional.empty();
        }
        if (lastModel.size() >= MAX_TRACKED) {
            lastModel.clear(); // threads that ended unseen: at worst a notice is said again
        }
        return model.equals(lastModel.put(key, model)) ? Optional.empty() : Optional.of(text(agent, model, unmet));
    }

    /** Takes back that the notice for {@code model} was said, when it could not be published. */
    void retract(String threadId, String agent, String model) {
        lastModel.remove(threadId + KEY_SEPARATOR + agent, model);
    }

    /** Forgets what was said on a thread, when it ends. */
    void forget(String threadId) {
        String prefix = threadId + KEY_SEPARATOR;
        lastModel.keySet().removeIf(k -> k.startsWith(prefix));
    }

    /** The prefix of an unmet size requirement: {@code size:large} is a model of at least the large class. */
    static final String SIZE_PREFIX = "size:";

    /** The unmet requirements worded for people: a capability by name, a size as "a model of at least <class>". */
    static String describe(List<String> unmet) {
        return unmet.stream()
                .map(u -> u.startsWith(SIZE_PREFIX) ? "a model of at least " + u.substring(SIZE_PREFIX.length()) : u)
                .collect(java.util.stream.Collectors.joining(", "));
    }

    /** The notice wording; a missing tool-calling adds that the findings are unverified. */
    static String text(String agent, String model, List<String> unmet) {
        String text = "The capability " + agent + " asked for (" + describe(unmet)
                + ") could not be matched by the accelerators available in the cluster. Its work ran on a lesser model ("
                + model + "), so quality may be lower and it may take longer.";
        if (unmet.contains(ToolLessChatModel.TOOL_CALLING)) {
            text += " It had no tool-capable model, so its findings come from general knowledge and are unverified.";
        }
        return text;
    }
}
