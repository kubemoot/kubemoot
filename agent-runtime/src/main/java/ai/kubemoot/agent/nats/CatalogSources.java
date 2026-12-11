package ai.kubemoot.agent.nats;

import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.BooleanSupplier;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * What each agent produced in one thread, read from the thread's stored results: the keys of the
 * successful calls it made, and the labels of the documents those results gave it. A failed call
 * backs nothing, so its key does not resolve. The thread's catalog only holds objects stored under
 * the thread's own prefix, so a key of another thread resolves to nothing; a key that carries this
 * thread's prefix is taken as the key relative to it.
 *
 * <p>A document label is a line {@code Document: <path>} or {@code Document: <path> (<link>)} in
 * a result (see {@code ChunkLabel}); a reference names the whole label, its path or its link, with
 * or without the leading {@code Document: }. Results are read lazily, once per agent, within the
 * room the discussion gives a result.
 */
final class CatalogSources implements SourcedClaims.Sources {

    private static final String DOCUMENT = "Document:";
    private static final Pattern LABEL_LINE = Pattern.compile("(?m)^[ \\t>*-]*Document:[ \\t]*(\\S.*?)[ \\t]*$");
    private static final Pattern PATH_AND_LINK = Pattern.compile("^(.*?)[ \\t]+\\((\\S.*)\\)$");
    /** The most bytes of one result read for its labels. */
    private static final int BYTES_PER_CHAR = 4;

    private final String threadPrefix;
    private final List<ThreadCatalog.Entry> calls;
    private final StoredResults.Reader reader;
    private final int perResultChars;
    private final BooleanSupplier timeUp;
    private final Map<String, Set<String>> labels = new HashMap<>();

    CatalogSources(StoredResults.Source source) {
        this(source.prefix(), source.calls(), source.reader(), source.perResult(), source.timeUp());
    }

    CatalogSources(String threadPrefix, List<ThreadCatalog.Entry> calls, StoredResults.Reader reader,
                   int perResultChars, BooleanSupplier timeUp) {
        this.threadPrefix = threadPrefix == null ? "" : threadPrefix;
        this.calls = calls;
        this.reader = reader;
        this.perResultChars = perResultChars;
        this.timeUp = timeUp;
    }

    @Override
    public boolean producedKey(String agent, String ref) {
        String key = ref.startsWith(threadPrefix) ? ref.substring(threadPrefix.length()) : ref;
        return calls.stream().anyMatch(e -> !e.error() && agent.equals(e.agent())
                && key.startsWith(agent + "/") && key.equals(e.relativeKey(threadPrefix)));
    }

    @Override
    public boolean givenLabel(String agent, String ref) {
        String wanted = withoutDocumentWord(ref);
        return !wanted.isEmpty() && labelsOf(agent).contains(wanted);
    }

    private synchronized Set<String> labelsOf(String agent) {
        return labels.computeIfAbsent(agent, this::readLabels);
    }

    /** Every form a label of the agent's results can be named by. */
    private Set<String> readLabels(String agent) {
        var forms = new HashSet<String>();
        for (var call : calls) {
            if (readable(call, agent)) {
                try {
                    var fetched = reader.read(call, Math.max(1, perResultChars) * BYTES_PER_CHAR);
                    if (fetched != null && fetched.text() != null) {
                        addForms(fetched.text(), forms);
                    }
                } catch (InterruptedException e) {
                    Thread.currentThread().interrupt();
                    break;
                }
            }
        }
        return forms;
    }

    /** A call of the agent that did not fail, while the time allows another read. */
    private boolean readable(ThreadCatalog.Entry call, String agent) {
        return !call.error() && agent.equals(call.agent()) && !timeUp.getAsBoolean();
    }

    private static void addForms(String text, Set<String> forms) {
        Matcher lines = LABEL_LINE.matcher(text);
        while (lines.find()) {
            String body = lines.group(1);
            forms.add(body);
            Matcher parts = PATH_AND_LINK.matcher(body);
            if (parts.matches()) {
                forms.add(parts.group(1));
                forms.add(parts.group(2));
            }
        }
    }

    private static String withoutDocumentWord(String ref) {
        String r = ref.strip();
        return r.startsWith(DOCUMENT) ? r.substring(DOCUMENT.length()).strip() : r;
    }
}
