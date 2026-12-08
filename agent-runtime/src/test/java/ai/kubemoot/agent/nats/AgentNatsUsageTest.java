package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.TreeSet;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import java.util.stream.Stream;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * Keeps the operator's grants for the crew agent user from drifting from what this runtime uses.
 * The operator's test (operator/pkg/mesh/permissions_agent_test.go) checks the agent user holds
 * exactly what the fixture lists. This test scans the runtime's code for the subject families it
 * builds, the buckets and streams it names, and the classes that call NATS, and requires the fixture
 * to list exactly those. A new subject family, bucket, stream or NATS-calling class fails here until
 * the fixture and the operator are updated.
 */
class AgentNatsUsageTest {

    private static final Path MAIN = Path.of("src/main/java");
    private static final Path FIXTURE = Path.of("..", "operator/pkg/mesh/testdata/agent-nats-usage.json");
    private static final Pattern SUBJECT_FAMILY = Pattern.compile("\"(kubemoot\\.[a-z]+\\.(?:[a-z]+\\.)?)\"");
    private static final Pattern ASSET_CONSTANT = Pattern.compile(
            "String\\s+\\w*(?:BASE|BUCKET)\\s*=\\s*\"([^\"]+)\"");
    private static final Pattern NATS_CALLER = Pattern.compile("import io\\.nats\\.client|getConnection\\(\\)");

    private static String sources(Path file) throws IOException {
        return Files.readString(file);
    }

    private static Iterable<Path> javaFiles() throws IOException {
        try (Stream<Path> walk = Files.walk(MAIN)) {
            var files = walk.filter(f -> f.toString().endsWith(".java")).toList();
            assertTrue(files.size() > 100, "the scan found no sources; the module layout changed");
            return files;
        }
    }

    private static JsonNode fixture() throws IOException {
        return new ObjectMapper().readTree(Files.readString(FIXTURE));
    }

    private static void addNames(TreeSet<String> out, JsonNode object) {
        object.fieldNames().forEachRemaining(out::add);
    }

    @Test
    void theFixtureListsExactlyTheSubjectFamiliesTheCodeBuilds() throws IOException {
        TreeSet<String> found = new TreeSet<>();
        for (Path f : javaFiles()) {
            Matcher m = SUBJECT_FAMILY.matcher(sources(f));
            while (m.find()) {
                found.add(m.group(1));
            }
        }
        TreeSet<String> listed = new TreeSet<>();
        fixture().path("subjectFamilies").forEach(n -> listed.add(n.asText()));
        assertEquals(found, listed, "the subject families in the code and in agent-nats-usage.json differ");
    }

    @Test
    void theFixtureListsExactlyTheBucketsAndStreamsTheCodeNames() throws IOException {
        TreeSet<String> found = new TreeSet<>();
        for (Path f : javaFiles()) {
            Matcher m = ASSET_CONSTANT.matcher(sources(f));
            while (m.find()) {
                found.add(m.group(1));
            }
        }
        JsonNode fx = fixture();
        TreeSet<String> listed = new TreeSet<>();
        for (String role : new String[] {"agent", "coordinator"}) {
            addNames(listed, fx.path(role).path("kv"));
            addNames(listed, fx.path(role).path("objects"));
            addNames(listed, fx.path(role).path("streams"));
        }
        addNames(listed, fx.path("knownUngranted").path("kv"));
        addNames(listed, fx.path("namedOnly").path("buckets"));
        fx.path("grantedByExplicitSubjects").forEach(n -> listed.add(n.asText()));
        listed.remove("_comment");
        assertEquals(found, listed, "the buckets and streams in the code and in agent-nats-usage.json differ");
    }

    @Test
    void theFixtureListsExactlyTheClassesThatCallNats() throws IOException {
        TreeSet<String> found = new TreeSet<>();
        for (Path f : javaFiles()) {
            if (NATS_CALLER.matcher(sources(f)).find()) {
                String name = f.getFileName().toString();
                found.add(name.substring(0, name.length() - ".java".length()));
            }
        }
        TreeSet<String> listed = new TreeSet<>();
        fixture().path("callSites").forEach(n -> listed.add(n.asText()));
        assertEquals(found, listed, "a class calls NATS that agent-nats-usage.json does not list (or the reverse): "
                + "work out which subjects, buckets and streams it needs and list them, then the operator's grants");
    }

    @Test
    void theAgentTakesItsInboxPrefixFromTheEnvironment() throws IOException {
        // The runtime sets no inbox of its own: the operator fills in the agent's prefix, which the fixture's
        // subscribe list names (_INBOX.{crew}.{agent}.agent.>).
        String settings = Files.readString(Path.of("..", "placement-core/src/main/java/ai/kubemoot/agent/nats/NatsConnectionSettings.java"));
        assertTrue(settings.contains("NATS_INBOX_PREFIX"), "the runtime no longer takes its inbox prefix from the environment");
        boolean listed = false;
        for (JsonNode s : fixture().path("agent").path("subscribe")) {
            listed |= s.asText().equals("_INBOX.{crew}.{agent}.agent.>");
        }
        assertTrue(listed, "the fixture does not name the agent inbox");
    }
}
