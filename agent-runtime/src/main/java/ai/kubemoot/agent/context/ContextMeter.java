package ai.kubemoot.agent.context;

import dev.langchain4j.agent.tool.ToolSpecification;

import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Deque;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;

/**
 * What this agent's context costs, as observed. It measures only what the agent can see exactly
 * and takes the rest from the model server:
 * <ul>
 *   <li>{@code promptChars}: the length of the rendered system prompt (all PromptModules), set
 *       whenever the prompt is built;</li>
 *   <li>{@code toolChars} and {@code tools}: the serialized tool definitions sent with a call
 *       and their count, set whenever the tool list is built or sent;</li>
 *   <li>per model, the prompt tokens the model server counted ({@code usage.prompt_tokens}):
 *       the latest call, and the mean over a bounded window of the latest calls. A call whose
 *       server returned no usage adds nothing. Tokens are never estimated.</li>
 * </ul>
 * Nothing here runs on a timer: the figures change when the prompt is built, the tools are
 * offered or a call returns. The heartbeat reads {@link #snapshot()}.
 */
public final class ContextMeter {

    /** How many of a model's latest calls the running mean covers. */
    static final int WINDOW = 20;

    /** Most models kept; the model unused longest is dropped first. */
    static final int MAX_MODELS = 16;

    /** One model's prompt tokens as its server counted them. */
    public record ModelTokens(String name, long lastPromptTokens, long avgPromptTokens, long samples) {
    }

    /** The figures at one moment. */
    public record Snapshot(long promptChars, long toolChars, long tools, List<ModelTokens> models) {
    }

    private final Object lock = new Object();
    private Long promptChars;
    private Long toolChars;
    private long tools;
    private final Map<String, Window> models = new LinkedHashMap<>();

    /** Records the length of the system prompt as rendered; a null prompt is an empty one. */
    public void promptRendered(String renderedPrompt) {
        long chars = renderedPrompt == null ? 0 : renderedPrompt.length();
        synchronized (lock) {
            promptChars = chars;
        }
    }

    /** Records the tool definitions the agent sends with a call. */
    public void toolsOffered(List<ToolSpecification> specs) {
        long chars = ToolDefinitionSize.chars(specs);
        long count = specs == null ? 0 : specs.size();
        synchronized (lock) {
            toolChars = chars;
            tools = count;
        }
    }

    /**
     * Records the prompt tokens a model server counted for one call. A missing or non-positive
     * figure means the server gave no usage: nothing is recorded.
     */
    public void promptTokens(String model, Integer tokens) {
        if (model == null || model.isEmpty() || tokens == null || tokens <= 0) {
            return;
        }
        synchronized (lock) {
            Window window = models.remove(model);
            if (window == null) {
                window = new Window();
            }
            window.add(tokens);
            models.put(model, window);
            while (models.size() > MAX_MODELS) {
                models.remove(models.keySet().iterator().next());
            }
        }
    }

    /**
     * The figures, or empty until both the prompt and the tools have been measured: an agent
     * that has measured nothing reports nothing, never a zero.
     */
    public Optional<Snapshot> snapshot() {
        synchronized (lock) {
            if (promptChars == null || toolChars == null) {
                return Optional.empty();
            }
            var out = new ArrayList<ModelTokens>(models.size());
            models.forEach((name, w) -> out.add(w.of(name)));
            return Optional.of(new Snapshot(promptChars, toolChars, tools, List.copyOf(out)));
        }
    }

    /** The latest counts of one model, oldest dropped past {@link #WINDOW}. */
    private static final class Window {
        private final Deque<Integer> counts = new ArrayDeque<>();
        private long sum;
        private int last;

        void add(int tokens) {
            counts.addLast(tokens);
            sum += tokens;
            last = tokens;
            if (counts.size() > WINDOW) {
                sum -= counts.removeFirst();
            }
        }

        ModelTokens of(String name) {
            return new ModelTokens(name, last, Math.round((double) sum / counts.size()), counts.size());
        }
    }
}
