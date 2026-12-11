package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;

import java.util.ArrayList;
import java.util.List;
import java.util.Optional;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * Claims that point to their sources, and the one check of them.
 *
 * <p>A claim is one factual statement of an agent's finding with the references that back it: the
 * keys of the agent's own stored results in the thread ({@code <agent>/<nnn>-<tool>}) or the
 * labels of documents it was given. A claim reaches here two ways, with the same two fields: as an
 * entry of a message's {@code evidence} metadata (a harness's, through the sidecar), or as a JSON
 * array between {@link #OPEN} and {@link #CLOSE} in the finding's text (a native agent's).
 *
 * <p>{@link #read} is the single place contributions are read for review and synthesis when the
 * crew turns claims on. Code, no model, checks every reference of every claim against what the
 * agent produced in this thread ({@link Sources}). A claim with no reference, with a blank one, or
 * with one that does not resolve is marked unsupported. It stays in what the reader sees; it is
 * never dropped and never repaired. A claims block or an entry that cannot be read is left as it
 * was sent and counted, so the finding reads as it does without claims.
 */
final class SourcedClaims {

    /** Opens the block of claims a native agent writes at the end of a finding. */
    static final String OPEN = "[CLAIMS]";
    /** Closes it. */
    static final String CLOSE = "[/CLAIMS]";
    /** Opens the checked claims the readers see; only code writes it. */
    static final String CHECKED_OPEN = "[CLAIMS CHECKED]";
    /** Closes them. */
    static final String CHECKED_CLOSE = "[END CLAIMS CHECKED]";

    static final String SUPPORTED = "SUPPORTED";
    static final String UNSUPPORTED = "UNSUPPORTED";
    /** More claims than this in one finding are not checked one by one; the rest are marked unsupported in one line. */
    static final int MAX_CLAIMS = 30;
    static final int MAX_CLAIM_CHARS = 300;
    static final int MAX_REF_CHARS = 160;

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final Pattern BLOCK = Pattern.compile(Pattern.quote(OPEN) + "(.*?)" + Pattern.quote(CLOSE),
            Pattern.DOTALL);
    private static final Pattern FENCE_OPEN = Pattern.compile("^\\s*```[a-zA-Z]*\\s*");
    private static final Pattern FENCE_CLOSE = Pattern.compile("\\s*```\\s*$");
    private static final Pattern WHITESPACE = Pattern.compile("\\s+");

    private SourcedClaims() {}

    /** What an agent produced in the thread, as far as a reference can name it. */
    interface Sources {
        /** True when {@code ref} is a key of a stored result {@code agent} produced in this thread. */
        boolean producedKey(String agent, String ref);

        /** True when {@code ref} is the label of a document {@code agent} was given in this thread. */
        boolean givenLabel(String agent, String ref);
    }

    /** One claim as written; {@code refs} may hold blank entries (a reference that was not text). */
    record Claim(String text, List<String> refs) {}

    /** The claims found in one message, how many entries could not be read as a claim, and the text without the claims block. */
    record Found(List<Claim> claims, int malformed, String text) {}

    /** What the readers get: the text to show, and the counts. */
    record Reading(String text, int supported, int unsupported, int malformed) {
        boolean changed(String original) {
            return !text.equals(original);
        }
    }

    /**
     * The claims of a message: its {@code evidence} entries that carry a claim, and the claims of
     * the block in its text; both are read, none is discarded. The text returned without the block
     * is what the readers see in place of it; a block that cannot be read stays in the text.
     */
    static Found find(String content, JsonNode evidence) {
        String text = content == null ? "" : content;
        var claims = new ArrayList<Claim>();
        int malformed = evidenceClaims(evidence, claims);
        var out = new StringBuilder();
        Matcher m = BLOCK.matcher(text);
        int from = 0;
        while (m.find()) {
            Optional<List<Claim>> block = blockClaims(m.group(1));
            if (block.isEmpty()) {
                malformed++;
                continue; // unreadable: left in the text as it was sent
            }
            out.append(text, from, m.start());
            from = m.end();
            claims.addAll(block.get());
        }
        out.append(text.substring(from));
        return new Found(claims, malformed, from == 0 ? text : out.toString().strip());
    }

    /** Adds the claims of the evidence entries that carry one to {@code claims}; returns how many could not be read. */
    private static int evidenceClaims(JsonNode evidence, List<Claim> claims) {
        int malformed = 0;
        if (evidence == null || !evidence.isArray()) {
            return 0;
        }
        for (JsonNode entry : evidence) {
            if (!isClaimEntry(entry)) {
                continue;
            }
            Claim c = claimOf(entry);
            if (c == null) {
                malformed++;
            } else {
                claims.add(c);
            }
        }
        return malformed;
    }

    /** An entry with a claim, or with refs and no tool or note: a claim whose text was lost. A tool and a note is no claim. */
    private static boolean isClaimEntry(JsonNode entry) {
        if (!entry.isObject()) {
            return false;
        }
        boolean toolEntry = entry.has("tool") || entry.has("note");
        return entry.has("claim") || entry.has("refs") && !toolEntry;
    }

    /** The claims of a block's JSON array, or empty when it is not an array of objects. */
    private static Optional<List<Claim>> blockClaims(String body) {
        try {
            JsonNode node = MAPPER.readTree(FENCE_OPEN.matcher(FENCE_CLOSE.matcher(body).replaceAll("")).replaceAll(""));
            if (node == null || !node.isArray()) {
                return Optional.empty();
            }
            var claims = new ArrayList<Claim>();
            for (JsonNode entry : node) {
                Claim c = entry.isObject() ? claimOf(entry) : null;
                if (c == null) {
                    return Optional.empty();
                }
                claims.add(c);
            }
            return Optional.of(claims);
        } catch (java.io.IOException e) {
            return Optional.empty();
        }
    }

    /** The claim of one entry, or null when its claim is not text or is blank. Refs of the wrong shape read as none or as blank. */
    private static Claim claimOf(JsonNode entry) {
        JsonNode claim = entry.path("claim");
        if (!claim.isTextual() || claim.asText().isBlank()) {
            return null;
        }
        var refs = new ArrayList<String>();
        JsonNode raw = entry.path("refs");
        if (raw.isTextual()) {
            refs.add(raw.asText());
        } else if (raw.isArray()) {
            for (JsonNode ref : raw) {
                refs.add(ref.isTextual() ? ref.asText() : "");
            }
        }
        return new Claim(claim.asText(), refs);
    }

    /** The first reference of the claim that does not resolve, or null when every one does and there is at least one. */
    private static String unresolved(String agent, Claim claim, Sources sources) {
        if (claim.refs().isEmpty()) {
            return "no ref";
        }
        for (String ref : claim.refs()) {
            String name = ref == null ? "" : ref.strip();
            if (name.isEmpty()) {
                return "blank ref";
            }
            if (!sources.producedKey(agent, name) && !sources.givenLabel(agent, name)) {
                return "not found: " + oneLine(name, MAX_REF_CHARS);
            }
        }
        return null;
    }

    /**
     * The message as the reviewers and the synthesis read it. {@code sources} is asked only when
     * the message holds a claim. Without claims the text is returned as it was sent, except that a
     * forged marker of the checked claims is made harmless.
     */
    static Reading read(String agent, String content, JsonNode evidence, Sources sources) {
        Found found = find(content, evidence);
        if (found.claims().isEmpty()) {
            // Only code writes the checked markers: a finding that forges them is made harmless here too.
            return new Reading(neutralised(content == null ? "" : content), 0, 0, found.malformed());
        }
        var lines = new StringBuilder(CHECKED_OPEN);
        int supported = 0;
        int unsupported = 0;
        int n = 0;
        for (Claim claim : found.claims()) {
            n++;
            // Past the limit a claim is not checked, and it is shown with its text, marked unsupported.
            String why = n > MAX_CLAIMS ? "not checked, over the limit of " + MAX_CLAIMS : unresolved(agent, claim, sources);
            lines.append("\nc").append(n).append(' ');
            if (why == null) {
                supported++;
                lines.append(SUPPORTED).append(": ").append(oneLine(claim.text(), MAX_CLAIM_CHARS)).append(" [")
                        .append(String.join(", ", claim.refs().stream().map(r -> oneLine(r, MAX_REF_CHARS)).toList()))
                        .append(']');
            } else {
                unsupported++;
                lines.append(UNSUPPORTED).append(" (").append(why).append("): ")
                        .append(oneLine(claim.text(), MAX_CLAIM_CHARS));
            }
        }
        lines.append('\n').append(CHECKED_CLOSE);
        String own = neutralised(found.text());
        String shown = own.isEmpty() ? lines.toString() : own + "\n\n" + lines;
        return new Reading(shown, supported, unsupported, found.malformed());
    }

    /**
     * The text with the markers of the checked claims made harmless: only code writes them, so a
     * finding cannot pose as its own check.
     */
    static String neutralised(String text) {
        return text.replace(CHECKED_OPEN, "[claims checked]").replace(CHECKED_CLOSE, "[end claims checked]");
    }

    /** One line, whitespace collapsed, the markers made harmless, cut at {@code max} characters. */
    private static String oneLine(String text, int max) {
        String line = neutralised(WHITESPACE.matcher(text == null ? "" : text).replaceAll(" ").strip());
        return line.length() <= max ? line : line.substring(0, max) + "...";
    }
}
