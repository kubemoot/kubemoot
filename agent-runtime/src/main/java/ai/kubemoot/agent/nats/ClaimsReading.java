package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;
import org.eclipse.microprofile.config.ConfigProvider;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.util.function.Function;

/**
 * The reading point of claims that point to their sources, for one reader: the coordinator's
 * synthesis or an agent's review. Off, the default, it is the identity: {@link #of} returns a
 * reader that gives back every text it is handed, asks nothing, and the prompt note is empty, so a
 * crew that did not turn claims on is read exactly as before. On, {@link SourcedClaims#read} is the
 * one check, for both readers.
 *
 * <p>The switch is {@code KUBEMOOT_CLAIMS_SOURCED}, set by the operator from the Crew's
 * {@code spec.claims.sourced} (the same name as {@code claims.EnvSourced} in the operator's Go
 * package).
 */
final class ClaimsReading {

    private static final Logger log = LoggerFactory.getLogger(ClaimsReading.class);
    static final String CONFIG_KEY = "kubemoot.claims.sourced";

    /** What a reader of one thread does with a message. */
    interface Reader {
        /** The text of a message as the reader sees it. */
        String read(String agent, String content, JsonNode evidence);
    }

    private static final Reader IDENTITY = (agent, content, evidence) -> content;

    /** The text that tells an agent how to write its claims, when the switch is on. */
    static final String PROMPT_NOTE = "--- Claims ---\n"
            + "ASSERT a finding that states facts ends with a block: " + SourcedClaims.OPEN
            + " a JSON array of {\"claim\": one factual statement, \"refs\": [what backs it]} " + SourcedClaims.CLOSE + "\n"
            + "ASSERT a ref is the key of one of your own calls (<agent>/<nnn>-<tool>, from your file descriptions) "
            + "or the label of a document you were given\n"
            + "ASSERT the table sees each claim marked " + SourcedClaims.SUPPORTED + " or " + SourcedClaims.UNSUPPORTED
            + " by what code could find behind its refs\n\n";

    private final boolean on;
    private final Function<String, SourcedClaims.Sources> sourcesOfThread;
    private final DiscussionMetrics metrics;

    ClaimsReading(boolean on, Function<String, SourcedClaims.Sources> sourcesOfThread, DiscussionMetrics metrics) {
        this.on = on;
        this.sourcesOfThread = sourcesOfThread;
        this.metrics = metrics;
    }

    /**
     * The reading of the agent this process runs: off unless the operator set the switch; on, its
     * sources are the thread's stored results, and when they cannot be read nothing resolves, so every
     * claim reads as unsupported.
     */
    static ClaimsReading fromConfig(NatsConnectionProvider natsProvider, ai.kubemoot.agent.chat.ChatService chatService,
                                    DiscussionMetrics metrics) {
        if (!configured()) {
            return off();
        }
        return new ClaimsReading(true, threadId -> {
            try {
                return new CatalogSources(new StoredResults(natsProvider, chatService).source(threadId));
            } catch (RuntimeException e) {
                log.warn("Could not read the stored results of thread {} to check claims: {}", threadId, e.getMessage());
                return new CatalogSources(StoredResults.Source.empty());
            }
        }, metrics);
    }

    /** A reading that is off: it changes nothing. */
    static ClaimsReading off() {
        return new ClaimsReading(false, null, null);
    }

    /** The switch as the operator set it for this agent: absent or anything but true is off. */
    static boolean configured() {
        try {
            return ConfigProvider.getConfig().getOptionalValue(CONFIG_KEY, Boolean.class).orElse(false);
        } catch (RuntimeException e) {
            log.warn("Could not read {}; claims stay off: {}", CONFIG_KEY, e.getMessage());
            return false;
        }
    }

    /**
     * A message's text without its claims block, for the readers that look for facts and not for
     * claims (a claim is a statement, not a result); as sent when off.
     */
    String withoutClaims(String content, JsonNode evidence) {
        return on ? SourcedClaims.find(content, evidence).text() : content;
    }

    boolean on() {
        return on;
    }

    /** The note for the agents' prompt: empty when off. */
    String promptNote() {
        return on ? PROMPT_NOTE : "";
    }

    /** The reader of one thread. Off, the identity; on, the check, whose sources are loaded the first time a claim is met. */
    Reader of(String threadId) {
        if (!on) {
            return IDENTITY;
        }
        var lazy = new LazySources(() -> sourcesOfThread.apply(threadId));
        return (agent, content, evidence) -> {
            var reading = SourcedClaims.read(agent, content, evidence, lazy);
            count(agent, threadId, reading);
            return reading.text();
        };
    }

    private void count(String agent, String threadId, SourcedClaims.Reading reading) {
        if (reading.supported() + reading.unsupported() + reading.malformed() == 0) {
            return;
        }
        log.info("Claims of {} in thread {}: {} supported, {} unsupported, {} unreadable", agent, threadId,
                reading.supported(), reading.unsupported(), reading.malformed());
        if (metrics != null) {
            metrics.claimsRead("supported", reading.supported());
            metrics.claimsRead("unsupported", reading.unsupported());
            metrics.claimsRead("malformed", reading.malformed());
        }
    }

    /** Sources that load when first asked. */
    private static final class LazySources implements SourcedClaims.Sources {
        private final java.util.function.Supplier<SourcedClaims.Sources> load;
        private SourcedClaims.Sources loaded;

        LazySources(java.util.function.Supplier<SourcedClaims.Sources> load) {
            this.load = load;
        }

        private synchronized SourcedClaims.Sources sources() {
            if (loaded == null) {
                loaded = load.get();
            }
            return loaded;
        }

        @Override
        public boolean producedKey(String agent, String ref) {
            return sources().producedKey(agent, ref);
        }

        @Override
        public boolean givenLabel(String agent, String ref) {
            return sources().givenLabel(agent, ref);
        }
    }
}
