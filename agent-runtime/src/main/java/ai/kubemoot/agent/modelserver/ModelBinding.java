package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.config.AgentProperties;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.util.concurrent.atomic.AtomicReference;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.io.File;
import java.io.IOException;
import java.util.HashMap;
import java.util.Map;
import java.util.Optional;

/**
 * The model choice the operator made for this agent, read when a call needs it.
 *
 * <p>Which models and servers exist changes while an agent runs: a ModelServer comes up, another
 * goes away. The operator therefore keeps that choice out of the pod template, where a change
 * restarts every agent, and writes it into the agent's policy ConfigMap as
 * {@value #FILE_NAME}, a JSON object keyed by the env var names the choice used to travel in
 * ({@code KUBEMOOT_MODEL_MODEL}, {@code KUBEMOOT_MODEL_ENDPOINT}, {@code KUBEMOOT_MODEL_SERVER},
 * the triage pair and the ranked candidate lists). The kubelet refreshes the mounted file; this
 * class re-reads it when it changes, so the static fallback model, the candidate ranking and the
 * labels a call reports follow the cluster with no restart.</p>
 *
 * <p>An entry the file lacks, or no file at all (an operator that still sets the env vars, or a
 * local run), falls back to the configured value, so an agent whose pods were built before the
 * binding existed keeps working until they roll once.</p>
 */
public final class ModelBinding {

    private static final Logger log = LoggerFactory.getLogger(ModelBinding.class);

    /** The binding's file name in the policy directory. */
    public static final String FILE_NAME = "model-binding.json";
    /** System property that overrides the binding file's path (tests, local runs). */
    public static final String FILE_PROPERTY = "kubemoot.model.binding-file";
    static final String DEFAULT_FILE = "/etc/kubemoot/policy/" + FILE_NAME;

    public static final String MODEL = "KUBEMOOT_MODEL_MODEL";
    public static final String ENDPOINT = "KUBEMOOT_MODEL_ENDPOINT";
    public static final String SERVER = "KUBEMOOT_MODEL_SERVER";
    public static final String TRIAGE_MODEL = "KUBEMOOT_TRIAGE_MODEL_MODEL_ID";
    public static final String TRIAGE_ENDPOINT = "KUBEMOOT_TRIAGE_MODEL_ENDPOINT";
    public static final String CANDIDATES_MULLING = "KUBEMOOT_MODEL_CANDIDATES_MULLING";
    public static final String CANDIDATES_TRIAGE = "KUBEMOOT_MODEL_CANDIDATES_TRIAGE";
    public static final String PREFER_FASTER_MULLING = "KUBEMOOT_MODEL_PREFER_FASTER_MULLING";
    public static final String PREFER_FASTER_TRIAGE = "KUBEMOOT_MODEL_PREFER_FASTER_TRIAGE";

    private static final ObjectMapper MAPPER = new ObjectMapper();

    /** What was read from a file: its identity (path, modified time, size) and its values. */
    private record Loaded(String path, long modified, long size, Map<String, String> values) {
        boolean is(File file, long modifiedAt, long sizeOf) {
            return path.equals(file.getPath()) && modified == modifiedAt && size == sizeOf;
        }
    }

    /** The static fallback's engine type and endpoint and the model bound (empty: the configured one), taken from one reading of the binding. */
    public record Choice(String server, String endpoint, Optional<String> model) {}

    private static final AtomicReference<Loaded> loaded = new AtomicReference<>(new Loaded("", 0L, -1L, Map.of()));
    /** How many times a changed file was parsed (tests: a bad file is judged once, not at every call). */
    static volatile int reads;

    private ModelBinding() {
    }

    /** The binding as published now; empty when there is none or it cannot be read. */
    public static Map<String, String> values() {
        File file = new File(System.getProperty(FILE_PROPERTY, DEFAULT_FILE));
        Loaded seen = loaded.get();
        if (!file.isFile()) {
            return seen.path().equals(file.getPath()) ? seen.values() : Map.of();
        }
        long modified = file.lastModified();
        long size = file.length();
        if (seen.is(file, modified, size)) {
            return seen.values();
        }
        return load(file, modified, size);
    }

    /**
     * One snapshot of the binding for a call that needs the model and its endpoint together: they
     * come from the same reading, so a rewrite between two reads cannot pair one server's model
     * with another's endpoint.
     */
    public static Choice choice(AgentProperties properties) {
        Map<String, String> v = values();
        return new Choice(
                text(v, SERVER).orElseGet(() -> properties.model().server()),
                text(v, ENDPOINT).orElseGet(() -> properties.model().endpoint()),
                text(v, MODEL));
    }

    private static synchronized Map<String, String> load(File file, long modified, long size) {
        Loaded current = loaded.get();
        if (current.is(file, modified, size)) {
            return current.values();
        }
        reads++;
        Map<String, String> good = current.path().equals(file.getPath()) ? current.values() : Map.of();
        try {
            Map<String, String> read = parse(MAPPER.readTree(file));
            String problem = invalid(read);
            if (problem != null) {
                // Remember this file as seen, so it is judged and reported once, not at every call.
                loaded.set(new Loaded(file.getPath(), modified, size, good));
                log.warn("Model binding at {} is invalid ({}); keeping the last one", file, problem);
                return good;
            }
            loaded.set(new Loaded(file.getPath(), modified, size, read));
            log.info("Model binding read from {}: model={} endpoint={}", file, read.get(MODEL), read.get(ENDPOINT));
            return read;
        } catch (IOException e) {
            loaded.set(new Loaded(file.getPath(), modified, size, good));
            log.warn("Model binding at {} is unreadable ({}); keeping the last one", file, e.getMessage());
            return good;
        }
    }

    /** Why a binding cannot be used, or null: a bound model needs its endpoint, or a call has nowhere to go. */
    private static String invalid(Map<String, String> read) {
        if (text(read, MODEL).isPresent() && text(read, ENDPOINT).isEmpty()) {
            return "a model without an endpoint";
        }
        return null;
    }

    private static Optional<String> text(Map<String, String> values, String name) {
        String v = values.get(name);
        return v == null || v.isBlank() ? Optional.empty() : Optional.of(v);
    }

    /** Text values by name; a value that is not text is skipped. Tree navigation, safe in a native build. */
    static Map<String, String> parse(JsonNode root) {
        Map<String, String> out = new HashMap<>();
        if (root != null && root.isObject()) {
            root.fields().forEachRemaining(e -> {
                if (e.getValue().isTextual()) {
                    out.put(e.getKey(), e.getValue().asText());
                }
            });
        }
        return Map.copyOf(out);
    }

    /** Forgets what was read, so the next call reads the file afresh (tests). */
    static synchronized void reset() {
        loaded.set(new Loaded("", 0L, -1L, Map.of()));
    }

    private static Optional<String> value(String name) {
        return text(values(), name);
    }

    /** The bound model, {@code configured} when none is published. */
    public static String modelName(String configured) {
        return value(MODEL).orElse(configured);
    }

    /** The static endpoint: the base URL of an OpenAI-compatible API on the bound server. */
    public static String staticEndpoint(AgentProperties properties) {
        return value(ENDPOINT).orElseGet(() -> properties.model().endpoint());
    }

    /** The engine type of the static endpoint. */
    public static String engineType(AgentProperties properties) {
        return value(SERVER).orElseGet(() -> properties.model().server());
    }

    /** The triage phase's model, when one is bound apart from the agent's own. */
    public static Optional<String> triageModelId(AgentProperties properties) {
        return value(TRIAGE_MODEL).or(() -> properties.triageModel().modelId());
    }

    /** The triage phase's endpoint, when one is bound apart from the agent's own. */
    public static Optional<String> triageEndpoint(AgentProperties properties) {
        return value(TRIAGE_ENDPOINT).or(() -> properties.triageModel().endpoint());
    }

    /** The named published value, else {@code configured}. */
    public static Optional<String> publishedOr(String name, Optional<String> configured) {
        return value(name).or(() -> configured);
    }

    /** The named published weight, else {@code configured}; a value that is not a number is ignored. */
    public static long weightOr(String name, long configured) {
        return value(name).map(v -> {
            try {
                return Long.parseLong(v.trim());
            } catch (NumberFormatException e) {
                return configured;
            }
        }).orElse(configured);
    }
}
