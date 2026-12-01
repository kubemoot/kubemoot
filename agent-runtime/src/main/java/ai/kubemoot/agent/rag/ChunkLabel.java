package ai.kubemoot.agent.rag;

import java.net.URI;
import java.net.URLEncoder;
import java.nio.charset.StandardCharsets;
import java.util.Locale;
import java.util.Map;
import java.util.regex.Pattern;

/**
 * The one-line label that names the document a retrieved chunk came from, built from the
 * metadata the indexer stored with the chunk: the file path, and a link when the source has
 * one. Every field is optional; a chunk without any of them gets no label.
 */
final class ChunkLabel {

    static final int MAX_PATH_CHARS = 160;
    static final int MAX_LINK_CHARS = 300;

    /** Anything that could end the line or hide text: control, format (bidi, zero-width), separator and whitespace characters. */
    private static final Pattern UNSAFE_CHARS = Pattern.compile("[\\p{Cc}\\p{Cf}\\p{Z}\\s]+");
    /** The characters that break a line or hide text; a link is never built from a value that holds one. */
    private static final Pattern LINE_BREAKING = Pattern.compile("[\\p{Cc}\\p{Cf}\\p{Zl}\\p{Zp}]");
    private static final String ELLIPSIS = "...";
    private static final String DOCUMENT = "Document: ";

    private ChunkLabel() {}

    /** The label line without a trailing newline, or an empty string when the metadata names no document. */
    static String of(Map<String, Object> metadata) {
        if (metadata == null || metadata.isEmpty()) return "";
        String filePath = text(metadata, "file_path");
        String address = webUrl(filePath, false);
        if (!address.isEmpty()) return DOCUMENT + clip(address, MAX_LINK_CHARS);
        // Same order as the query services' source_path, without their last resort "source": that is
        // only the loader type ("git", "url"), which names no document.
        String path = clip(filePath.isEmpty() ? firstText(metadata, "key", "full_tool_name") : filePath, MAX_PATH_CHARS);
        if (path.isEmpty()) return "";
        String link = gitLink(metadata);
        return link.isEmpty() ? DOCUMENT + path : DOCUMENT + path + " (" + link + ")";
    }

    /** A web link to a git document at the indexed branch, or to its repository when the branch or path is unknown. */
    private static String gitLink(Map<String, Object> metadata) {
        String repo = webUrl(text(metadata, "repo_url"), true);
        if (repo.isEmpty()) return "";
        String ref = linkText(metadata, "ref");
        String path = repoPath(repo, metadata);
        if (ref.isEmpty() || path.isEmpty()) return limit(repo);
        return limit(repo + "/blob/" + encodePath(ref) + "/" + encodePath(path));
    }

    /** The path from the repository root: stored by newer indexes, else file_path without its leading clone directory. */
    private static String repoPath(String repo, Map<String, Object> metadata) {
        String stored = linkText(metadata, "repo_path");
        if (!stored.isEmpty()) return stored;
        String filePath = linkText(metadata, "file_path");
        String clone = repo.substring(repo.lastIndexOf('/') + 1);
        return filePath.startsWith(clone + "/") ? filePath.substring(clone.length() + 1) : "";
    }

    /**
     * The address of an http(s) URL without credentials, query or fragment (a signed URL carries its secret in
     * the query), or empty when the value is not such a URL. A repository address also loses its ".git" suffix.
     */
    private static String webUrl(String value, boolean repository) {
        URI uri = parseWebUri(value);
        if (uri == null) return "";
        String port = uri.getPort() < 0 ? "" : ":" + uri.getPort();
        String path = uri.getRawPath() == null ? "" : uri.getRawPath();
        String base = uri.getScheme().toLowerCase(Locale.ROOT) + "://" + uri.getHost() + port + path;
        return repository ? stripRepoSuffix(base) : base;
    }

    /** The parsed URL when it is http(s) with a host, else null. */
    private static URI parseWebUri(String value) {
        if (value.isEmpty()) return null;
        try {
            URI uri = URI.create(value);
            String scheme = uri.getScheme();
            boolean web = "http".equalsIgnoreCase(scheme) || "https".equalsIgnoreCase(scheme);
            return web && uri.getHost() != null ? uri : null;
        } catch (IllegalArgumentException e) {
            return null;
        }
    }

    private static String stripRepoSuffix(String base) {
        String trimmed = base.endsWith("/") ? base.substring(0, base.length() - 1) : base;
        return trimmed.endsWith(".git") ? trimmed.substring(0, trimmed.length() - 4) : trimmed;
    }

    private static String encodePath(String path) {
        var out = new StringBuilder();
        for (String segment : path.split("/", -1)) {
            if (out.length() > 0) out.append('/');
            out.append(URLEncoder.encode(segment, StandardCharsets.UTF_8).replace("+", "%20"));
        }
        return out.toString();
    }

    private static String firstText(Map<String, Object> metadata, String... keys) {
        for (String key : keys) {
            String value = text(metadata, key);
            if (!value.isEmpty()) return value;
        }
        return "";
    }

    /** A string field on one line with control characters and runs of whitespace collapsed; empty when absent or not text. */
    private static String text(Map<String, Object> metadata, String key) {
        return metadata.get(key) instanceof String value ? UNSAFE_CHARS.matcher(value).replaceAll(" ").trim() : "";
    }

    /** A field's own text for a link, untouched (the link encodes it), or empty when it holds a line-breaking character. */
    private static String linkText(Map<String, Object> metadata, String key) {
        if (!(metadata.get(key) instanceof String value) || LINE_BREAKING.matcher(value).find()) return "";
        return value.strip();
    }

    /** A long path keeps its tail, which holds the file name; the cut falls between whole characters. */
    private static String clip(String value, int max) {
        int length = value.codePointCount(0, value.length());
        if (length <= max) return value;
        int keep = max - ELLIPSIS.length();
        return ELLIPSIS + value.substring(value.offsetByCodePoints(0, length - keep));
    }

    /** A link too long to read is left out; a cut link would not open. */
    private static String limit(String link) {
        return link.length() <= MAX_LINK_CHARS ? link : "";
    }
}
