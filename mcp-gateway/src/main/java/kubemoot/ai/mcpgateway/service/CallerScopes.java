package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.http.HttpHeaders;
import org.springframework.stereotype.Service;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.NoSuchFileException;
import java.nio.file.Path;
import java.nio.file.attribute.FileTime;
import java.util.HashMap;
import java.util.HashSet;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.Map;
import java.util.Optional;
import java.util.Set;
import java.util.concurrent.atomic.AtomicReference;

/**
 * The scope of each caller of the gateway's search and load tools. With no caller header configured
 * a caller sees every tool. With one, the header carries the subject a tool gateway in front
 * verified, and the caller sees the tools the list file names for that subject: a caller with no
 * header, an unknown subject, a missing list and a list that cannot be read all see none. The list
 * is read again when the file changes, which is how the operator's update reaches a running gateway.
 *
 * <p>The header is a claim any pod that reaches the port can make, so it is only as good as the
 * network rule that makes the tool gateway the port's one client. Where the CNI does not enforce
 * NetworkPolicy that rule is not there. {@link #admit} therefore refuses a request with no caller
 * header at all, so a pod that sends nothing gets nothing; a pod that forges the header still
 * needs a CNI that enforces the policy. The operator, which has no caller header, is recognised
 * by the gateway's admin token it already holds (no second secret).
 */
@Service
public class CallerScopes {

    private static final Logger log = LoggerFactory.getLogger(CallerScopes.class);

    /**
     * The subject of the operator, recognised by the admin token. It starts with a NUL, which no HTTP
     * header value can carry, so no caller can send it in the caller header and be taken for the operator.
     */
    public static final String OPERATOR_SUBJECT = "\u0000operator";

    private static final String BEARER = "bearer ";

    private final String header;
    private final Path file;
    private final ObjectMapper mapper;
    private final byte[] operatorDigest;
    private final AtomicReference<Snapshot> snapshot = new AtomicReference<>(Snapshot.EMPTY);

    public CallerScopes(McpGatewayProperties properties, ObjectMapper mapper) {
        this(properties, mapper, "");
    }

    @Autowired
    public CallerScopes(McpGatewayProperties properties, ObjectMapper mapper,
            @Value("${mcp.gateway.admin.token:}") String operatorToken) {
        this.operatorDigest = operatorToken == null || operatorToken.isBlank() ? null : digest(operatorToken);
        var callers = properties.getCallers();
        this.header = callers.getHeader() == null ? "" : callers.getHeader().trim();
        this.file = callers.getFile() == null || callers.getFile().isBlank() ? null : Path.of(callers.getFile());
        this.mapper = mapper;
    }

    /** A gateway with no tool gateway in front: every caller sees every tool. */
    public static CallerScopes unscoped() {
        return new CallerScopes(new McpGatewayProperties(), new ObjectMapper());
    }

    /** Whether callers are told apart at all. */
    public boolean scoped() {
        return !header.isEmpty();
    }

    /** The request header that names the caller; empty when callers are not told apart. */
    public String headerName() {
        return header;
    }

    /** A request's caller: the subject its scope belongs to, and what it may use. */
    public record Caller(String subject, CallerScope scope) {}

    /**
     * Who is calling. Without callers the request is let through unrestricted. With callers, a
     * request that presents the gateway's admin token is the operator and is unrestricted; any
     * other must carry the caller header, and one that does not is refused (empty), as is one
     * whose header claims the operator's subject.
     */
    public Optional<Caller> admit(HttpHeaders headers) {
        if (!scoped()) {
            return Optional.of(new Caller("", CallerScope.unrestricted()));
        }
        if (isOperator(headers)) {
            return Optional.of(new Caller(OPERATOR_SUBJECT, CallerScope.unrestricted()));
        }
        String subject = headers.getFirst(header);
        if (subject == null || subject.isBlank() || OPERATOR_SUBJECT.equals(subject)) {
            return Optional.empty();
        }
        return Optional.of(new Caller(subject, forSubject(subject)));
    }

    private boolean isOperator(HttpHeaders headers) {
        String auth = headers.getFirst(HttpHeaders.AUTHORIZATION);
        if (operatorDigest == null || auth == null || auth.length() <= BEARER.length()
                || !auth.regionMatches(true, 0, BEARER, 0, BEARER.length())) {
            return false;
        }
        return MessageDigest.isEqual(operatorDigest, digest(auth.substring(BEARER.length()).trim()));
    }

    private static byte[] digest(String value) {
        try {
            return MessageDigest.getInstance("SHA-256").digest(value.getBytes(StandardCharsets.UTF_8));
        } catch (NoSuchAlgorithmException e) {
            throw new IllegalStateException("SHA-256 is unavailable", e);
        }
    }

    /** The scope of the caller whose subject the tool gateway sent; none when it sent no subject. */
    public CallerScope forSubject(String subject) {
        if (!scoped()) {
            return CallerScope.unrestricted();
        }
        if (subject == null || subject.isBlank()) {
            return CallerScope.none();
        }
        Set<String> tools = current().tools().get(subject);
        if (tools == null) {
            return CallerScope.none();
        }
        return (server, tool) -> tools.contains(key(server, tool));
    }

    private static String key(String server, String tool) {
        return server + '\u0000' + tool;
    }

    private Snapshot current() {
        if (file == null) {
            return Snapshot.EMPTY;
        }
        Snapshot seen = snapshot.get();
        try {
            Path real = file.toRealPath();
            FileTime modified = Files.getLastModifiedTime(real);
            long size = Files.size(real);
            if (seen.matches(real, modified, size)) {
                return seen;
            }
            return reload(real, modified, size);
        } catch (NoSuchFileException e) {
            return replace(Snapshot.EMPTY);
        } catch (IOException e) {
            log.warn("The list of callers cannot be read; no caller sees a tool: {}", e.getClass().getSimpleName());
            return replace(Snapshot.EMPTY);
        }
    }

    private synchronized Snapshot reload(Path real, FileTime modified, long size) throws IOException {
        Snapshot held = snapshot.get();
        if (held.matches(real, modified, size)) {
            return held;
        }
        Map<String, Set<String>> parsed = new HashMap<>();
        try {
            JsonNode callers = mapper.readTree(Files.readAllBytes(real)).path("callers");
            callers.fields().forEachRemaining(entry -> parsed.put(entry.getKey(), toolsOf(entry.getValue())));
        } catch (IOException e) {
            log.warn("The list of callers is not valid; no caller sees a tool: {}", e.getClass().getSimpleName());
            parsed.clear();
        }
        Snapshot next = new Snapshot(real, modified, size, parsed);
        snapshot.set(next);
        return next;
    }

    private synchronized Snapshot replace(Snapshot next) {
        snapshot.set(next);
        return next;
    }

    private static Set<String> toolsOf(JsonNode list) {
        Set<String> out = new HashSet<>();
        for (JsonNode tool : list) {
            out.add(key(tool.path("server").asText(), tool.path("tool").asText()));
        }
        return out;
    }

    private record Snapshot(Path path, FileTime modified, long size, Map<String, Set<String>> tools) {
        static final Snapshot EMPTY = new Snapshot(null, null, -1, Map.of());

        boolean matches(Path p, FileTime m, long s) {
            return p.equals(path) && m.equals(modified) && s == size;
        }
    }
}
