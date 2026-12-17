package ai.kubemoot.agent.requester;

import ai.kubemoot.agent.prompt.PromptFiles;
import java.util.Map;
import java.util.regex.Pattern;

/**
 * The one line of context every agent's turn starts with: the asker's date and zone, and where
 * the agent runs. The date is the one fixed when the question arrived (never the clock time), so
 * the line is the same for every turn of a discussion and a prompt cache holds across them. The
 * namespace and crew come from the runtime, so a prompt does not have to carry them.
 *
 * <p>The words are the prompt file turn-context.md. The sidecar builds the same line for harness
 * agents (agent-sidecar, a2a.ContextLine) from the same file, so the two cannot drift apart.
 */
public final class TurnContext {

    /** The prompt file that holds the words of the line. */
    static final String FILE = "turn-context.md";

    private TurnContext() {
    }

    /**
     * The line, for example {@code Today is 2026-11-20 (America/New_York). Your namespace is
     * crew-my-crew. You are part of the crew my-crew.} A part that is not known is left out;
     * empty when nothing is known. {@code callerShown} is the principal a crew chose to tell its agents about
     * (see {@link #callerSentence}), added at the end; null adds nothing.
     */
    public static String line(Requester requester, String namespace, String crew, Principal callerShown) {
        var line = new StringBuilder();
        String date = requester == null ? null : requester.requestDate();
        if (date != null) {
            line.append(today(date, requester.timeZone()));
        }
        String place = place(namespace, crew);
        if (!place.isEmpty()) {
            line.append(line.length() > 0 ? " " : "").append(place);
        }
        String caller = callerSentence(callerShown);
        if (!caller.isEmpty()) {
            line.append(line.length() > 0 ? " " : "").append(caller);
        }
        return line.toString();
    }

    private static String today(String date, String zone) {
        return zone == null
                ? PromptFiles.render(FILE, "today", Map.of("date", date))
                : PromptFiles.render(FILE, "today-zone", Map.of("date", date, "zone", zone));
    }

    /** The longest label put in a prompt, the same bound the gateway stamps. */
    static final int MAX_LABEL_CHARS = 64;

    /** A label holds the characters of a user name or an email address; the gateway's rule, same fixture on both sides. */
    private static final Pattern LABEL = Pattern.compile("[A-Za-z0-9._@:/+=-]+");

    /** A handle is a hash; anything else could carry text into the prompt, so it names no caller. */
    private static final Pattern HANDLE = Pattern.compile("[A-Za-z0-9._:=-]{1,128}");

    /** True for a principal with a kind that is not anonymous. */
    private static boolean isNamedCaller(Principal principal) {
        if (principal == null) {
            return false;
        }
        String kind = principal.kind();
        return kind != null && !kind.isEmpty() && !Principal.KIND_ANONYMOUS.equals(kind);
    }

    /** True when the principal's id is a plain-token handle. */
    private static boolean hasUsableHandle(Principal principal) {
        return principal.id() != null && HANDLE.matcher(principal.id()).matches();
    }

    /**
     * The sentence that names the caller to an agent: the opaque handle, which is the principal's
     * hashed id and stable across questions, and the label when the door stamped one. It says both
     * are data. A handle or label with a character outside the allowed ones is left out, never
     * altered, so the sentence is always plain tokens. Empty for no principal, an anonymous caller
     * and a principal with no usable handle.
     */
    public static String callerSentence(Principal principal) {
        if (!isNamedCaller(principal) || !hasUsableHandle(principal)) {
            return "";
        }
        String label = label(principal.displayName());
        return label.isEmpty()
                ? PromptFiles.render(FILE, "caller", Map.of("handle", principal.id()))
                : PromptFiles.render(FILE, "caller-label", Map.of("handle", principal.id(), "label", label));
    }

    /** The label cut to the bound, or empty when it holds a character a label may not. */
    static String label(String name) {
        if (name == null) {
            return "";
        }
        String cut = name.length() > MAX_LABEL_CHARS ? name.substring(0, MAX_LABEL_CHARS) : name;
        return LABEL.matcher(cut).matches() ? cut : "";
    }

    /** The system prompt followed by the line, or the prompt alone when the line is empty. */
    public static String appendTo(String systemPrompt, String line) {
        String prompt = systemPrompt == null ? "" : systemPrompt;
        if (line == null || line.isEmpty()) {
            return prompt;
        }
        return prompt.isEmpty() ? line : prompt + "\n\n" + line;
    }

    /**
     * Where the agent runs, one sentence per fact, so a small model cannot take the crew's name
     * for the namespace.
     */
    private static String place(String namespace, String crew) {
        boolean hasNamespace = namespace != null && !namespace.isBlank();
        boolean hasCrew = crew != null && !crew.isBlank();
        String where = hasNamespace ? PromptFiles.render(FILE, "namespace", Map.of("namespace", namespace)) : "";
        String part = hasCrew ? PromptFiles.render(FILE, "crew", Map.of("crew", crew)) : "";
        return hasNamespace && hasCrew ? where + " " + part : where + part;
    }
}
