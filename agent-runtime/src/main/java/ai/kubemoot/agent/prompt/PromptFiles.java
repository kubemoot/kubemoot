package ai.kubemoot.agent.prompt;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.NoSuchFileException;
import java.nio.file.Path;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.atomic.AtomicReference;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import org.eclipse.microprofile.config.ConfigProvider;

/**
 * The words the runtime says to a model, read by file name from the agent's policy directory (the
 * one that holds system.txt). The operator writes each file there from the agent's prompt layers
 * (base, Moot, crew, agent); the runtime holds no instruction text of its own, only the protocol
 * facts it matches on. A file that is missing is a {@link PromptFileException}, never a default.
 *
 * <p>A file is plain text with {@code ${name}} placeholders the caller fills. A file with several
 * texts marks each with a line {@code <!-- section: name -->}; the text of a section is what lies
 * between its marker and the next, with the blank lines at both ends removed. A prompt file is
 * read once: a change rolls the pod.
 */
public final class PromptFiles {

    /** Names the directory when it is not beside the system prompt file; tests and local runs set it. */
    public static final String DIRECTORY_PROPERTY = "agent.prompt-files-dir";

    private static final String SYSTEM_PROMPT_FILE_KEY = "kubemoot.system-prompt-file";
    private static final String DEFAULT_DIRECTORY = "/etc/kubemoot/policy";
    private static final Pattern PLACEHOLDER = Pattern.compile("\\$\\{([A-Za-z][A-Za-z0-9_.]*)}");
    private static final Pattern SECTION = Pattern.compile("(?m)^<!-- section: ([A-Za-z0-9._-]+) -->[ \\t]*$");

    private static final Map<String, String> CACHE = new ConcurrentHashMap<>();
    private static final Map<String, Map<String, String>> SECTIONS = new ConcurrentHashMap<>();
    private static final AtomicReference<Path> DIRECTORY = new AtomicReference<>();

    private PromptFiles() {
    }

    /** Reads files from {@code dir} from now on, forgetting what was read. For tests. */
    public static void useDirectory(Path dir) {
        DIRECTORY.set(dir);
        CACHE.clear();
        SECTIONS.clear();
    }

    /** The text of a file, with blank lines at both ends removed. */
    public static String text(String file) {
        return CACHE.computeIfAbsent(directory().resolve(file).toString(), key -> read(Path.of(key), file));
    }

    /** True when the policy directory holds the file. */
    public static boolean exists(String file) {
        return Files.isRegularFile(directory().resolve(file));
    }

    /** One section of a file, with blank lines at both ends removed. */
    public static String section(String file, String name) {
        Map<String, String> sections = SECTIONS.computeIfAbsent(directory().resolve(file).toString(),
                key -> sections(text(file)));
        String found = sections.get(name);
        if (found == null) {
            throw new PromptFileException("prompt file " + file + " has no section '" + name + "' (it has "
                    + sections.keySet() + "); the operator writes it from the PromptModule that gives " + file);
        }
        return found;
    }

    /**
     * One section of a file that must hold {@code token} (a placeholder or a protocol marker the
     * runtime relies on); a section without it is a {@link PromptFileException}, not a silent gap.
     */
    public static String sectionHolding(String file, String name, String token) {
        String found = section(file, name);
        if (!found.contains(token)) {
            throw new PromptFileException("prompt file " + file + " section '" + name + "' lacks " + token
                    + ", which the runtime fills or matches on; the operator writes it from the PromptModule that gives "
                    + file);
        }
        return found;
    }

    /** One section that must hold {@code token}, rendered as {@link #render(String, Map)}. */
    public static String renderHolding(String file, String name, String token, Map<String, String> values) {
        return fill(sectionHolding(file, name, token), values);
    }

    /** The file with each {@code ${name}} the values hold replaced; a name the values lack stays as written. */
    public static String render(String file, Map<String, String> values) {
        return fill(text(file), values);
    }

    /** One section of a file, rendered as {@link #render(String, Map)}. */
    public static String render(String file, String section, Map<String, String> values) {
        return fill(section(file, section), values);
    }

    /** {@code template} with each {@code ${name}} the values hold replaced, in one pass: a value is never searched again. */
    public static String fill(String template, Map<String, String> values) {
        Matcher m = PLACEHOLDER.matcher(template);
        StringBuilder out = new StringBuilder();
        while (m.find()) {
            String value = values.get(m.group(1));
            m.appendReplacement(out, Matcher.quoteReplacement(value == null ? m.group() : value));
        }
        return m.appendTail(out).toString();
    }

    static Map<String, String> sections(String text) {
        Map<String, String> found = new LinkedHashMap<>();
        Matcher m = SECTION.matcher(text);
        String name = null;
        int from = 0;
        while (m.find()) {
            if (name != null) {
                found.put(name, text.substring(from, m.start()).strip());
            }
            name = m.group(1);
            from = m.end();
        }
        if (name != null) {
            found.put(name, text.substring(from).strip());
        }
        return found;
    }

    private static String read(Path path, String file) {
        try {
            return Files.readString(path, StandardCharsets.UTF_8).strip();
        } catch (NoSuchFileException e) {
            throw new PromptFileException("prompt file " + file + " is missing from " + path.getParent()
                    + ": the operator writes it from the base prompt layer, so check the BasePromptFiles condition"
                    + " of this Agent and the PromptModules labelled kubemoot.ai/layer=base", e);
        } catch (IOException e) {
            throw new PromptFileException("prompt file " + file + " cannot be read from " + path.getParent()
                    + ": " + e.getMessage(), e);
        }
    }

    private static Path directory() {
        Path dir = DIRECTORY.get();
        if (dir == null) {
            dir = resolveDirectory();
            DIRECTORY.set(dir);
        }
        return dir;
    }

    private static Path resolveDirectory() {
        String property = System.getProperty(DIRECTORY_PROPERTY);
        if (property != null && !property.isBlank()) {
            return Path.of(property);
        }
        return configuredPromptFile().map(p -> Path.of(p).toAbsolutePath().getParent()).orElse(Path.of(DEFAULT_DIRECTORY));
    }

    private static Optional<String> configuredPromptFile() {
        try {
            return ConfigProvider.getConfig().getOptionalValue(SYSTEM_PROMPT_FILE_KEY, String.class)
                    .filter(v -> !v.isBlank());
        } catch (RuntimeException e) {
            return Optional.empty();
        }
    }
}
