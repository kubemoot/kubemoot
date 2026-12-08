package ai.kubemoot.placement;

import ai.kubemoot.agent.modelserver.DemandBoard;
import ai.kubemoot.agent.modelserver.KvTicketStore;
import ai.kubemoot.agent.modelserver.ServerSelector;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.nio.file.Files;
import java.nio.file.Path;

import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * Keeps the operator's grants for the placement user from drifting from what this service uses.
 * The operator's test (operator/pkg/mesh/permissions_placement_test.go) checks its grants cover
 * the fixture; this test checks the fixture still names what the code uses.
 */
class PlacementNatsUsageTest {

    private static JsonNode fixture() throws Exception {
        return new ObjectMapper().readTree(Files.readString(
                Path.of("..", "operator", "pkg", "mesh", "testdata", "placement-nats-usage.json")));
    }

    private static String wakePrefix() throws Exception {
        var f = Class.forName("ai.kubemoot.agent.modelserver.NatsModelLifecycle").getDeclaredField("SUBJECT_PREFIX");
        f.setAccessible(true);
        return (String) f.get(null);
    }

    @Test
    void theFixtureNamesEveryBucketTheServiceOpens() throws Exception {
        JsonNode buckets = fixture().path("buckets");
        for (String b : new String[] {KvTicketStore.BUCKET, DemandBoard.BUCKET, ServerSelector.STATE_BUCKET,
                Leadership.LEADER_BUCKET}) {
            assertTrue(buckets.has(b), "the service opens bucket " + b + " but the usage fixture does not list it");
        }
    }

    @Test
    void theFixtureNamesTheWakeSubjectAndTheTicketSweep() throws Exception {
        boolean wake = false;
        boolean purge = false;
        for (JsonNode s : fixture().path("publish")) {
            wake |= s.asText().startsWith(wakePrefix());
            purge |= s.asText().equals("$JS.API.STREAM.PURGE.KV_" + KvTicketStore.BUCKET);
        }
        assertTrue(wake, "the wake subject prefix " + wakePrefix() + " must be in the usage fixture");
        assertTrue(purge, "the ticket sweep's stream purge must be in the usage fixture");
    }
}
