package ai.kubemoot.agent.nats;

import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.BooleanSupplier;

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
    /** What may stand before {@code Document:} on a label line: a quote or list marker and blanks. */
    private static final String LABEL_LEAD = " \t>*-";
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
        // Results are read line by line with no regular expression: a result is untrusted text.
        text.lines().forEach(line -> {
            String body = labelBody(line);
            if (body == null) {
                return;
            }
            forms.add(body);
            int open = linkStart(body);
            if (open > 0) {
                forms.add(trimBlanksEnd(body.substring(0, open)));
                forms.add(body.substring(open + 1, body.length() - 1));
            }
        });
    }

    /** The label after {@code Document:} on a line, without its blanks, or null when the line is no label. */
    static String labelBody(String line) {
        int i = 0;
        while (i < line.length() && LABEL_LEAD.indexOf(line.charAt(i)) >= 0) {
            i++;
        }
        if (!line.startsWith(DOCUMENT, i)) {
            return null;
        }
        i += DOCUMENT.length();
        while (i < line.length() && isBlank(line.charAt(i))) {
            i++;
        }
        String body = trimBlanksEnd(line.substring(i));
        return body.isEmpty() || Character.isWhitespace(body.charAt(0)) ? null : body;
    }

    /**
     * Where the link's opening parenthesis is in {@code <path> (<link>)}: the first one a blank precedes
     * that has a non-blank after it (the body starts with a non-blank, so the path is never empty), with the label ending in the closing parenthesis; -1 when there is none.
     */
    private static int linkStart(String body) {
        int last = body.length() - 1;
        if (body.charAt(last) != ')') {
            return -1;
        }
        for (int j = 1; j < last - 1; j++) {
            if (body.charAt(j) == '(' && isBlank(body.charAt(j - 1)) && !Character.isWhitespace(body.charAt(j + 1))) {
                return j;
            }
        }
        return -1;
    }

    private static boolean isBlank(char c) {
        return c == ' ' || c == '\t';
    }

    private static String trimBlanksEnd(String s) {
        int end = s.length();
        while (end > 0 && isBlank(s.charAt(end - 1))) {
            end--;
        }
        return s.substring(0, end);
    }

    private static String withoutDocumentWord(String ref) {
        String r = ref.strip();
        return r.startsWith(DOCUMENT) ? r.substring(DOCUMENT.length()).strip() : r;
    }
}
