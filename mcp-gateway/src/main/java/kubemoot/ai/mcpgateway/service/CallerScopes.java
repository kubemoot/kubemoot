package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.stereotype.Service;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.NoSuchFileException;
import java.nio.file.Path;
import java.nio.file.attribute.FileTime;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Map;
import java.util.Set;

/**
 * The scope of each caller of the gateway's search and load tools. With no caller header configured
 * a caller sees every tool. With one, the header carries the subject a tool gateway in front
 * verified, and the caller sees the tools the list file names for that subject: a caller with no
 * header, an unknown subject, a missing list and a list that cannot be read all see none. The list
 * is read again when the file changes, which is how the operator's update reaches a running gateway.
 */
@Service
public class CallerScopes {

    private static final Logger log = LoggerFactory.getLogger(CallerScopes.class);

    private final String header;
    private final Path file;
    private final ObjectMapper mapper;
    private volatile Snapshot snapshot = Snapshot.EMPTY;

    public CallerScopes(McpGatewayProperties properties, ObjectMapper mapper) {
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
        Snapshot seen = snapshot;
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
        if (snapshot.matches(real, modified, size)) {
            return snapshot;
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
        snapshot = next;
        return next;
    }

    private synchronized Snapshot replace(Snapshot next) {
        snapshot = next;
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
