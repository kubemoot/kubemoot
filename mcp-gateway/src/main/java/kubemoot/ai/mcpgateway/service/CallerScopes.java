package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.authz.Refusal;
import kubemoot.ai.mcpgateway.authz.WorkloadVerifier;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.http.HttpHeaders;
import org.springframework.stereotype.Service;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.NoSuchFileException;
import java.nio.file.Path;
import java.nio.file.attribute.FileTime;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.atomic.AtomicReference;

/**
 * The one place that says who is calling, for the REST routes and the MCP endpoint alike. A caller
 * presents a ServiceAccount token as {@code Authorization: Bearer}; the {@link WorkloadVerifier}
 * proves whose it is, and the callers list the operator writes says whether that account is a caller
 * of this gateway, which tools it may use and which discussion folders it may name. No other header
 * identifies anyone. The operator is recognised by the gateway's admin token it already holds. The
 * list is read again when the file changes, which is how the operator's update reaches a running
 * gateway.
 */
@Service
public class CallerScopes {

    private static final Logger log = LoggerFactory.getLogger(CallerScopes.class);

    /** The request attribute that holds the {@link Caller} a request was admitted as. */
    public static final String CALLER_ATTRIBUTE = "kubemoot.gateway.caller";

    /**
     * The subject of the operator. It starts with a NUL, which no Kubernetes user name carries, so no
     * account is ever taken for the operator.
     */
    public static final String OPERATOR_SUBJECT = "\u0000operator";

    private static final String BEARER = "bearer ";
    private static final String DEFAULT_ACCOUNT = ":default";

    private final Path file;
    private final ObjectMapper mapper;
    private final byte[] operatorDigest;
    private final WorkloadVerifier verifier;
    private final AtomicReference<Snapshot> snapshot = new AtomicReference<>(Snapshot.EMPTY);

    public CallerScopes(McpGatewayProperties properties, ObjectMapper mapper,
            @Value("${mcp.gateway.admin.token:}") String operatorToken, WorkloadVerifier verifier) {
        this.operatorDigest = operatorToken == null || operatorToken.isBlank() ? null : digest(operatorToken);
        String configured = properties.getCallers().getFile();
        this.file = configured == null || configured.isBlank() ? null : Path.of(configured);
        this.mapper = mapper;
        this.verifier = verifier;
    }

    /**
     * Who is calling.
     *
     * @throws Refusal 401 with no token or one that is not valid for this gateway, 403 for an account
     *                 that is not a caller of it, 503 when the gateway cannot decide
     */
    public Caller admit(HttpHeaders headers) {
        String token = bearer(headers.getFirst(HttpHeaders.AUTHORIZATION));
        if (token == null) {
            throw new Refusal(401, "refused: the request carries no ServiceAccount token (Authorization: Bearer); "
                    + "a caller presents a token projected for the audience kubemoot-mcp-gateway");
        }
        if (isOperator(token)) {
            return new Caller(OPERATOR_SUBJECT, CallerScope.unrestricted(), Set.of(), true);
        }
        return listed(verifier.verify(token).subject());
    }

    private Caller listed(String subject) {
        Snapshot list = current();
        if (!list.loaded()) {
            throw new Refusal(503, "refused: the gateway holds no callers list yet, which the operator writes");
        }
        Set<String> tools = list.tools().get(subject);
        if (tools == null) {
            throw new Refusal(403, notACaller(subject));
        }
        CallerScope scope = (server, tool) -> tools.contains(key(server, tool));
        return new Caller(subject, scope, list.folders().getOrDefault(subject, Set.of()), false);
    }

    private static String notACaller(String subject) {
        if (subject.endsWith(DEFAULT_ACCOUNT)) {
            return "refused: " + subject + " is the namespace's default account, which is never a caller; "
                    + "an agent needs the crew's agent account (<crew>-agents)";
        }
        return "refused: " + subject + " is not a caller of this gateway; an agent runs as its crew's agent "
                + "account and a tool server names its tools in spec.callsTools";
    }

    private static String bearer(String authorization) {
        if (authorization == null || authorization.length() <= BEARER.length()
                || !authorization.regionMatches(true, 0, BEARER, 0, BEARER.length())) {
            return null;
        }
        String token = authorization.substring(BEARER.length()).strip();
        return token.isEmpty() ? null : token;
    }

    private boolean isOperator(String token) {
        return operatorDigest != null && MessageDigest.isEqual(operatorDigest, digest(token));
    }

    private static byte[] digest(String value) {
        try {
            return MessageDigest.getInstance("SHA-256").digest(value.getBytes(StandardCharsets.UTF_8));
        } catch (NoSuchAlgorithmException e) {
            throw new IllegalStateException("SHA-256 is unavailable", e);
        }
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
            log.warn("The list of callers cannot be read; no caller is admitted: {}", e.getClass().getSimpleName());
            return replace(Snapshot.EMPTY);
        }
    }

    private synchronized Snapshot reload(Path real, FileTime modified, long size) throws IOException {
        Snapshot held = snapshot.get();
        if (held.matches(real, modified, size)) {
            return held;
        }
        Snapshot next = parse(real, modified, size);
        snapshot.set(next);
        return next;
    }

    private Snapshot parse(Path real, FileTime modified, long size) {
        try {
            JsonNode root = mapper.readTree(Files.readAllBytes(real));
            JsonNode callers = root.path("callers");
            if (!callers.isObject()) {
                log.warn("The list of callers holds no callers object; no caller is admitted");
                return new Snapshot(real, modified, size, false, Map.of(), Map.of());
            }
            Map<String, Set<String>> tools = new HashMap<>();
            callers.fields().forEachRemaining(entry -> tools.put(entry.getKey(), toolsOf(entry.getValue())));
            Map<String, Set<String>> folders = new HashMap<>();
            root.path("folders").fields().forEachRemaining(entry -> folders.put(entry.getKey(), textsOf(entry.getValue())));
            return new Snapshot(real, modified, size, true, tools, folders);
        } catch (IOException e) {
            log.warn("The list of callers is not valid; no caller is admitted: {}", e.getClass().getSimpleName());
            return new Snapshot(real, modified, size, false, Map.of(), Map.of());
        }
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

    private static Set<String> textsOf(JsonNode list) {
        Set<String> out = new HashSet<>();
        list.forEach(item -> out.add(item.asText()));
        return out;
    }

    private record Snapshot(Path path, FileTime modified, long size, boolean loaded,
                            Map<String, Set<String>> tools, Map<String, Set<String>> folders) {
        static final Snapshot EMPTY = new Snapshot(null, null, -1, false, Map.of(), Map.of());

        boolean matches(Path p, FileTime m, long s) {
            return p.equals(path) && m.equals(modified) && s == size;
        }
    }
}
