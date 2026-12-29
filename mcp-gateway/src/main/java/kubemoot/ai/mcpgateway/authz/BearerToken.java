package kubemoot.ai.mcpgateway.authz;

import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.HexFormat;

/** The one reading of an {@code Authorization: Bearer} header, and the comparison of a static token. */
public final class BearerToken {

    private static final String SCHEME = "bearer ";

    private BearerToken() {
    }

    /** The token of the header, without surrounding space, or null when the header carries none. */
    public static String from(String authorization) {
        if (authorization == null || authorization.length() <= SCHEME.length()
                || !authorization.regionMatches(true, 0, SCHEME, 0, SCHEME.length())) {
            return null;
        }
        String token = authorization.substring(SCHEME.length()).strip();
        return token.isEmpty() ? null : token;
    }

    /** The SHA-256 of a token: equal-length digests compare independently of the token's length. */
    public static byte[] digest(String token) {
        try {
            return MessageDigest.getInstance("SHA-256").digest(token.getBytes(StandardCharsets.UTF_8));
        } catch (NoSuchAlgorithmException e) {
            throw new IllegalStateException("SHA-256 is unavailable", e);
        }
    }

    /** The digest in hex, the key a verified or refused token is remembered by. */
    public static String digestHex(String token) {
        return HexFormat.of().formatHex(digest(token));
    }

    /** Whether {@code presented} has the digest {@code expected}, compared in constant time. */
    public static boolean matches(byte[] expected, String presented) {
        return expected != null && presented != null && MessageDigest.isEqual(expected, digest(presented));
    }
}
