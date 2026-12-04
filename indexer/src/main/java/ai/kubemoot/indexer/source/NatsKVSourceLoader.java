package ai.kubemoot.indexer.source;

import ai.kubemoot.agent.nats.NatsConnectionSettings;
import com.fasterxml.jackson.core.type.TypeReference;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.nats.client.Connection;
import io.nats.client.JetStreamApiException;
import io.nats.client.KeyValue;
import io.nats.client.Nats;
import io.nats.client.Options;
import io.nats.client.api.KeyValueEntry;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.ai.document.Document;
import org.springframework.stereotype.Component;

import java.io.IOException;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.StringJoiner;

/**
 * Loads documents from a NATS KV bucket.
 *
 * <p>Reads a JSON array of resume objects from the configured bucket/key and
 * converts each entry into a Document for embedding. Each entry becomes one
 * document (no chunking needed - they are small).
 *
 * <p>The array is a combined pool written by the operator's resume_sync.go.
 * Each element is either an agent resume (has a "role" field, no "kind") or a
 * skill resume with discriminator {@code "kind":"skill"}. A pure-agent array
 * (no skills defined) is handled identically to the pre-Skills behaviour.
 *
 * <p>Environment variables:
 * <ul>
 *   <li>{@code NATS_URL} - NATS server URL</li>
 *   <li>{@code KUBEMOOT_NATS_KV_BUCKET} - KV bucket name</li>
 *   <li>{@code KUBEMOOT_NATS_KV_KEY} - Key within the bucket</li>
 *   <li>{@code NATS_CREDS_FILE} and {@code NATS_INBOX_PREFIX} - the Job's own user and reply prefix; the
 *   user may read this one bucket and nothing else</li>
 * </ul>
 */
@Component
public class NatsKVSourceLoader implements SourceLoader {

    private static final Logger logger = LoggerFactory.getLogger(NatsKVSourceLoader.class);

    private final ObjectMapper objectMapper = new ObjectMapper();

    private static final String SOURCE_NATS_KV = "nats-kv";

    public NatsKVSourceLoader() {
        // No initialization required; the ObjectMapper is created at field
        // declaration and Spring instantiates this component via this constructor.
    }

    @Override
    public boolean supports(String sourceType) {
        return SOURCE_NATS_KV.equalsIgnoreCase(sourceType);
    }

    @Override
    public List<Document> load() {
        String natsUrl = requireEnv("NATS_URL");
        String bucket = requireEnv("KUBEMOOT_NATS_KV_BUCKET");
        String key = requireEnv("KUBEMOOT_NATS_KV_KEY");

        logger.info("Reading from NATS KV: bucket={}, key={}, url={}", bucket, key, natsUrl);

        try (Connection nc = Nats.connect(connectionOptions(natsUrl, System::getenv))) {
            KeyValue kv = nc.keyValue(bucket);
            List<Map<String, Object>> entries = readEntries(kv, bucket, key);

            logger.info("Parsed {} resume entries from NATS KV", entries.size());

            List<Document> documents = new ArrayList<>();
            for (Map<String, Object> entry : entries) {
                Document doc = buildDocument(entry, bucket, key);
                if (doc != null) {
                    documents.add(doc);
                }
            }

            logger.info("Created {} documents from NATS KV resume entries", documents.size());
            return documents;

        } catch (IOException e) {
            throw new java.io.UncheckedIOException("Failed to read from NATS KV bucket=" + bucket + " key=" + key, e);
        } catch (Exception e) {
            throw new IllegalStateException("Failed to read from NATS KV bucket=" + bucket + " key=" + key, e);
        }
    }

    /**
     * Reads the resume pool from the key. A missing key means no resumes were published yet: it
     * returns an empty list and logs once at info. A record that exists but cannot be read or
     * parsed fails the run.
     */
    List<Map<String, Object>> readEntries(KeyValue kv, String bucket, String key)
            throws IOException, JetStreamApiException {
        KeyValueEntry entry = kv.get(key);
        if (entry == null) {
            logger.info("No resume record yet in NATS KV bucket={} key={}; nothing to index", bucket, key);
            return List.of();
        }
        List<Map<String, Object>> entries = objectMapper.readValue(entry.getValue(), new TypeReference<>() {});
        if (entries == null) {
            throw new IOException("The resume record in bucket=" + bucket + " key=" + key + " is not a JSON array");
        }
        return entries;
    }

    /**
     * The connection the indexing Job makes: the URL, the CA bundle, and the Job's own user
     * ({@code NATS_CREDS_FILE}: read of the one bucket the RAGSource names) with its own reply prefix
     * ({@code NATS_INBOX_PREFIX}), read the way every Kubemoot component reads them.
     */
    static Options connectionOptions(String natsUrl, java.util.function.Function<String, String> getenv) {
        return NatsConnectionSettings.fromEnvironment(getenv).configure(new Options.Builder().server(natsUrl)).build();
    }

    /**
     * Returns the value of an environment variable the nats-kv source needs, or
     * throws IllegalArgumentException when it is unset or blank.
     */
    static String requireEnv(String name) {
        return requireValue(name, System.getenv(name));
    }

    static String requireValue(String name, String value) {
        if (value == null || value.isBlank()) {
            throw new IllegalArgumentException(name + " is required for nats-kv source");
        }
        return value;
    }

    /**
     * Dispatch a single resume-pool entry to the correct document builder.
     * Returns null and logs a warning when the entry cannot be parsed (so the
     * caller skips it without crashing the indexing run).
     */
    Document buildDocument(Map<String, Object> entry, String bucket, String key) {
        if (entry == null) {
            logger.warn("Skipping null resume entry in bucket={} key={}", bucket, key);
            return null;
        }
        Object kindObj = entry.get("kind");
        if ("skill".equals(kindObj)) {
            return buildSkillDocument(entry, bucket, key);
        }
        // Treat anything without kind="skill" as an agent resume (the pre-Skills
        // contract: agent elements have a "role" field and no "kind").
        return buildAgentDocument(entry, bucket, key);
    }

    /**
     * Build a Document from an agent resume entry.
     * Metadata: kind=agent, agent_name=<name>, source, bucket, key.
     */
    private Document buildAgentDocument(Map<String, Object> entry, String bucket, String key) {
        Object name = entry.get("name");
        if (name == null) {
            logger.warn("Skipping agent resume with missing name in bucket={} key={}", bucket, key);
            return null;
        }
        String text = buildResumeText(entry);
        Map<String, Object> metadata = new HashMap<>();
        metadata.put("source", SOURCE_NATS_KV);
        metadata.put("bucket", bucket);
        metadata.put("key", key);
        metadata.put("kind", "agent");
        metadata.put("agent_name", name);
        return new Document(text, metadata);
    }

    /**
     * Build a Document from a skill resume entry.
     * Metadata: kind=skill, skill_name=<name>, source, bucket, key.
     * agent_name is intentionally NOT set on skill documents.
     *
     * <p>Text format mirrors the operator's BuildSkillResumeText in
     * kubemoot/operator/internal/controller/resume_hash.go. Keep the two in sync.
     */
    private Document buildSkillDocument(Map<String, Object> entry, String bucket, String key) {
        Object name = entry.get("name");
        if (name == null) {
            logger.warn("Skipping skill resume with missing name in bucket={} key={}", bucket, key);
            return null;
        }
        String text = buildSkillText(entry);
        Map<String, Object> metadata = new HashMap<>();
        metadata.put("source", SOURCE_NATS_KV);
        metadata.put("bucket", bucket);
        metadata.put("key", key);
        metadata.put("kind", "skill");
        metadata.put("skill_name", name);
        return new Document(text, metadata);
    }

    /**
     * Build the embedded text for a skill resume entry.
     *
     * <p>Format mirrors the operator's BuildSkillResumeText() in
     * kubemoot/operator/internal/controller/resume_hash.go.
     * Any change to the format here must be reflected there and vice versa.
     */
    String buildSkillText(Map<String, Object> entry) {
        StringJoiner joiner = new StringJoiner("\n");
        joiner.add("Skill: " + entry.getOrDefault("name", "unknown"));
        String description = (String) entry.get("description");
        if (description != null && !description.isBlank()) {
            joiner.add("Description: " + description);
        }
        return joiner.toString();
    }

    /**
     * Build a human-readable text representation of an agent resume,
     * matching the format from the operator's BuildResumeText() in
     * kubemoot/operator/internal/controller/resume_hash.go. Only the declared
     * fields are embedded: a long system prompt would bury the short statement of
     * what the agent answers and pull the ranking toward the prompt's vocabulary.
     */
    String buildResumeText(Map<String, Object> resume) {
        StringJoiner joiner = new StringJoiner("\n");

        joiner.add("Agent: " + resume.getOrDefault("name", "unknown"));
        joiner.add("Role: " + resume.getOrDefault("role", "specialist"));
        addText(joiner, "Description: ", (String) resume.get("description"));
        addText(joiner, "Summary: ", (String) resume.get("triageSummary"));
        addList(joiner, "Keywords: ", resume.get("keywords"));
        addList(joiner, "Tools: ", resume.get("tools"));
        addList(joiner, "Channels: ", resume.get("channels"));

        return joiner.toString();
    }

    /** Adds {@code label + value} when the value is non-blank. */
    private static void addText(StringJoiner joiner, String label, String value) {
        if (value != null && !value.isBlank()) {
            joiner.add(label + value);
        }
    }

    /** Adds {@code label} and the comma-joined strings when the value is a non-empty list. */
    @SuppressWarnings("unchecked")
    private static void addList(StringJoiner joiner, String label, Object value) {
        if (value instanceof List<?> list && !list.isEmpty()) {
            joiner.add(label + String.join(", ", (List<String>) list));
        }
    }
}
