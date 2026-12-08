package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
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

    private static final List<Path> MAIN = List.of(Path.of("src/main/java"),
            Path.of("..", "placement-core/src/main/java"));
    private static final Path FIXTURE = Path.of("..", "operator/pkg/mesh/testdata/agent-nats-usage.json");
    private static final Pattern KUBEMOOT_LITERAL = Pattern.compile("\"(kubemoot\\.[^\"]*)\"");
    private static final Pattern ASSET_CONSTANT = Pattern.compile(
            "String\\s+\\w*(?:BASE|BUCKET)\\s*=\\s*\"([^\"]+)\"");
    /** The class that builds the crew's subjects; it calls no NATS API itself. */
    private static final String SUBJECT_BUILDER = "CrewScope";
    private static final Pattern NATS_CALLER = Pattern.compile("import io\\.nats\\.client|getConnection\\(\\)|\\.link\\(\\)|\\bNatsLink\\b");

    private static String sources(Path file) throws IOException {
        return Files.readString(file);
    }

    private static List<Path> javaFiles() throws IOException {
        List<Path> files = new ArrayList<>();
        for (Path dir : MAIN) {
            try (Stream<Path> walk = Files.walk(dir)) {
                files.addAll(walk.filter(f -> f.toString().endsWith(".java")).toList());
            }
        }
        assertTrue(files.size() > 100, "the scan found no sources; the module layout changed");
        return files;
    }

    private static String className(Path f) {
        String name = f.getFileName().toString();
        return name.substring(0, name.length() - ".java".length());
    }

    private static JsonNode fixture() throws IOException {
        return new ObjectMapper().readTree(Files.readString(FIXTURE));
    }

    private static void addNames(TreeSet<String> out, JsonNode object) {
        object.fieldNames().forEachRemaining(out::add);
    }

    @Test
    void theFixtureListsExactlyTheKubemootLiteralsOfTheClassesThatCallNats() throws IOException {
        // Every "kubemoot.*" string literal in a class that calls NATS is either a subject (or a subject
        // prefix) or something else (a config key, a span attribute): the fixture classifies each, so a new
        // subject is never missed as "just another literal".
        TreeSet<String> found = new TreeSet<>();
        for (Path f : javaFiles()) {
            String text = sources(f);
            if (!NATS_CALLER.matcher(text).find() && !className(f).equals(SUBJECT_BUILDER)) {
                continue;
            }
            Matcher m = KUBEMOOT_LITERAL.matcher(text);
            while (m.find()) {
                found.add(m.group(1));
            }
        }
        JsonNode fx = fixture();
        TreeSet<String> listed = new TreeSet<>();
        fx.path("subjectLiterals").forEach(n -> listed.add(n.asText()));
        fx.path("notSubjectLiterals").forEach(n -> listed.add(n.asText()));
        assertEquals(found, listed, "the kubemoot.* literals in the NATS-calling classes and in "
                + "agent-nats-usage.json differ: list a new subject in subjectLiterals and the grants");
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
                found.add(className(f));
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
