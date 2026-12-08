package ai.kubemoot.placement;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.TreeSet;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import java.util.stream.Stream;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * Keeps the operator's grants for the placement user from drifting from what this service uses.
 * The operator's test (operator/pkg/mesh/permissions_placement_test.go) checks the placement user
 * holds exactly what the fixture lists. This test scans the code of the service and of
 * placement-core for the buckets it opens, the requests it sends and the stream purges it makes,
 * and requires the fixture to list exactly that set. A new bucket, request, purge or other
 * NATS call the scan does not recognise fails here until the fixture and the operator are updated.
 */
class PlacementNatsUsageTest {

    private static final Path ROOT = Path.of("..");
    private static final List<Path> SOURCES = List.of(
            ROOT.resolve("placement-service/src/main"), ROOT.resolve("placement-core/src/main"));
    private static final Pattern BUCKET_CONSTANT = Pattern.compile(
            "String\\s+(\\w*BUCKET)\\s*=\\s*\"([^\"]+)\"");
    private static final Pattern SUBJECT_CONSTANT = Pattern.compile("String\\s+SUBJECT_PREFIX\\s*=\\s*\"([^\"]+)\"");
    private static final Pattern KEY_VALUE_CALL = Pattern.compile("\\.keyValue\\(\\s*([^),]+?)\\s*[),]");
    private static final Pattern RAW_CALL = Pattern.compile(
            "\\b(?:conn|connection|nats\\w*|require\\(\\))\\.(?:request\\w*|publish|subscribe|createDispatcher|jetStream)\\(");
    private static final Pattern STREAM_PURGE = Pattern.compile("purgeDeletes\\(|purgeStream\\(");
    private static final Pattern MANAGEMENT = Pattern.compile("jetStreamManagement\\(");

    private record Source(String cls, String text) {}

    private static List<Source> sources() throws IOException {
        List<Source> out = new ArrayList<>();
        for (Path dir : SOURCES) {
            try (Stream<Path> walk = Files.walk(dir)) {
                for (Path p : walk.filter(f -> f.toString().endsWith(".java")).toList()) {
                    String name = p.getFileName().toString();
                    out.add(new Source(name.substring(0, name.length() - 5), Files.readString(p)));
                }
            }
        }
        assertTrue(out.size() > 20, "the scan found no sources; the module layout changed");
        return out;
    }

    private static JsonNode fixture() throws Exception {
        return new ObjectMapper().readTree(Files.readString(
                ROOT.resolve("operator/pkg/mesh/testdata/placement-nats-usage.json")));
    }

    private static TreeSet<String> names(JsonNode array) {
        TreeSet<String> out = new TreeSet<>();
        array.forEach(n -> out.add(n.asText()));
        return out;
    }

    /** Bucket literals by "Class.NAME", so a qualified reference resolves. */
    private static Map<String, String> bucketConstants(List<Source> sources) {
        Map<String, String> out = new HashMap<>();
        for (Source s : sources) {
            Matcher m = BUCKET_CONSTANT.matcher(s.text());
            while (m.find()) {
                out.put(s.cls() + "." + m.group(1), m.group(2));
            }
        }
        return out;
    }

    private static String resolve(Source in, String arg, Map<String, String> constants) {
        String key = arg.contains(".") ? arg : in.cls() + "." + arg;
        return constants.get(key);
    }

    @Test
    void theFixtureListsExactlyTheBucketsTheCodeOpens() throws Exception {
        List<Source> sources = sources();
        Map<String, String> constants = bucketConstants(sources);
        TreeSet<String> opened = new TreeSet<>(constants.values());
        for (Source s : sources) {
            Matcher m = KEY_VALUE_CALL.matcher(s.text());
            while (m.find()) {
                String arg = m.group(1);
                boolean known = resolve(s, arg, constants) != null || arg.equals("bucket");
                assertTrue(known, s.cls() + " opens a bucket through " + arg
                        + ", which this scan cannot resolve: use a *BUCKET constant holding the name");
            }
        }
        JsonNode buckets = fixture().path("buckets");
        TreeSet<String> listed = new TreeSet<>();
        buckets.fieldNames().forEachRemaining(listed::add);
        assertEquals(opened, listed, "the buckets in the code and in placement-nats-usage.json differ");
    }

    @Test
    void theFixtureListsExactlyTheRequestsAndPurgesTheCodeMakes() throws Exception {
        List<Source> sources = sources();
        Map<String, String> constants = bucketConstants(sources);
        TreeSet<String> expected = new TreeSet<>();
        for (Source s : sources) {
            if (s.text().contains("requestWithTimeout(")) {
                Matcher m = SUBJECT_CONSTANT.matcher(s.text());
                assertTrue(m.find(), s.cls() + " sends a request without a SUBJECT_PREFIX constant");
                expected.add(m.group(1) + "*");
            }
            if (STREAM_PURGE.matcher(s.text()).find()) {
                Matcher m = KEY_VALUE_CALL.matcher(s.text());
                assertTrue(m.find(), s.cls() + " purges a stream the scan cannot tie to a bucket");
                String bucket = resolve(s, m.group(1), constants);
                assertTrue(bucket != null, s.cls() + " purges through an unresolved bucket");
                expected.add("$JS.API.STREAM.PURGE.KV_" + bucket);
            }
            Matcher raw = RAW_CALL.matcher(s.text());
            while (raw.find()) {
                assertTrue(raw.group(0).contains("requestWithTimeout") || s.cls().equals("NatsModelLifecycle"),
                        s.cls() + " calls NATS directly (" + raw.group(0)
                                + "); list its subject in placement-nats-usage.json and extend this scan");
            }
            if (MANAGEMENT.matcher(s.text()).find()) {
                assertEquals("KvKeys", s.cls(), s.cls() + " uses JetStream management beyond the key listing's stream info");
            }
        }
        assertEquals(expected, names(fixture().path("publish")),
                "the requests and purges in the code and in placement-nats-usage.json differ");
    }

    @Test
    void theFixtureNamesThePlacementInboxTheServiceRepliesOn() throws Exception {
        // The service sets no inbox of its own: NatsConnectionSettings takes NATS_INBOX_PREFIX, which the
        // operator fills in for the placement component.
        String settings = Files.readString(ROOT.resolve(
                "placement-core/src/main/java/ai/kubemoot/agent/nats/NatsConnectionSettings.java"));
        assertTrue(settings.contains("NATS_INBOX_PREFIX"), "the service no longer takes its inbox prefix from the environment");
        assertEquals(new TreeSet<>(List.of("_INBOX.cluster.placement.>")), names(fixture().path("subscribe")));
    }
}
