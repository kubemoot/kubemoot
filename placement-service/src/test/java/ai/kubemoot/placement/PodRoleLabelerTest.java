package ai.kubemoot.placement;

import io.fabric8.kubernetes.api.model.Pod;
import io.fabric8.kubernetes.api.model.PodBuilder;
import io.fabric8.kubernetes.client.KubernetesClient;
import io.fabric8.kubernetes.client.server.mock.EnableKubernetesMockClient;
import org.junit.jupiter.api.Test;

import java.time.Duration;
import java.util.ArrayList;
import java.util.List;
import java.util.Optional;
import java.util.concurrent.Executor;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;

/** The role label on this replica's own Pod: written on a change, retried after a failure, never elsewhere. */
@EnableKubernetesMockClient(crud = true)
class PodRoleLabelerTest {

    private static final String NS = "kubemoot";
    private static final String POD = "placement-abc";

    KubernetesClient client;

    private static ServiceSettings settings(String pod, String namespace) {
        return new ServiceSettings(Optional.empty(), "h", Duration.ofSeconds(15), Duration.ofMinutes(10), "algorithm",
                Optional.ofNullable(pod), Optional.ofNullable(namespace));
    }

    /** Runs each task when asked, so a test decides when the write happens. */
    static final class Queue implements Executor {
        final List<Runnable> tasks = new ArrayList<>();

        @Override
        public void execute(Runnable task) {
            tasks.add(task);
        }

        void runAll() {
            while (!tasks.isEmpty()) {
                tasks.remove(0).run();
            }
        }
    }

    /** Records each write instead of making it. */
    static final class Writes implements PodRoleLabeler.PodPatcher {
        final List<String> values = new ArrayList<>();
        int failNext;

        @Override
        public void label(String namespace, String pod, String value) {
            if (failNext > 0) {
                failNext--;
                throw new IllegalStateException("API server unreachable");
            }
            values.add(namespace + "/" + pod + "=" + value);
        }
    }

    @Test
    void theLeaderLabelIsSetThenRemovedOnTheFakeApiServer() {
        Pod pod = new PodBuilder().withNewMetadata().withName(POD).withNamespace(NS)
                .addToLabels("app", "placement").endMetadata().build();
        client.pods().inNamespace(NS).resource(pod).create();
        var labeler = new PodRoleLabeler(settings(POD, NS), PodRoleLabeler.patcherFor(client), Runnable::run);

        labeler.mark(true);
        var labels = client.pods().inNamespace(NS).withName(POD).get().getMetadata().getLabels();
        assertEquals("leader", labels.get(PodRoleLabeler.LABEL));
        assertEquals("placement", labels.get("app"), "other labels are kept");

        labeler.mark(false);
        labels = client.pods().inNamespace(NS).withName(POD).get().getMetadata().getLabels();
        assertNull(labels.get(PodRoleLabeler.LABEL));
        assertEquals("placement", labels.get("app"));
    }

    @Test
    void theMergePatchSetsOrRemovesOnlyTheRoleLabel() {
        assertEquals("{\"metadata\":{\"labels\":{\"kubemoot.ai/placement-role\":\"leader\"}}}",
                PodRoleLabeler.mergePatch("leader"));
        assertEquals("{\"metadata\":{\"labels\":{\"kubemoot.ai/placement-role\":null}}}",
                PodRoleLabeler.mergePatch(null));
    }

    @Test
    void aWriteIsMadeOnlyWhenTheRoleChanges() {
        var writes = new Writes();
        var labeler = new PodRoleLabeler(settings(POD, NS), writes, Runnable::run);
        labeler.mark(false);
        labeler.mark(false);
        labeler.mark(true);
        labeler.mark(true);
        labeler.mark(false);
        assertEquals(List.of("kubemoot/placement-abc=null", "kubemoot/placement-abc=leader",
                "kubemoot/placement-abc=null"), writes.values);
    }

    @Test
    void aFailedWriteIsAskedAgainOnTheNextStep() {
        var writes = new Writes();
        writes.failNext = 1;
        var labeler = new PodRoleLabeler(settings(POD, NS), writes, Runnable::run);
        labeler.mark(true);
        assertEquals(List.of(), writes.values);
        labeler.mark(true);
        assertEquals(List.of("kubemoot/placement-abc=leader"), writes.values);
    }

    @Test
    void aRoleThatChangesWhileAWriteIsQueuedIsWrittenOnceAsTheLatest() {
        var writes = new Writes();
        var queue = new Queue();
        var labeler = new PodRoleLabeler(settings(POD, NS), writes, queue);
        labeler.mark(true);
        labeler.mark(false);
        labeler.mark(true);
        assertEquals(1, queue.tasks.size(), "one write task at a time");
        queue.runAll();
        assertEquals(List.of("kubemoot/placement-abc=leader"), writes.values);
    }

    @Test
    void withoutAPodNameOrNamespaceNothingIsWritten() {
        var writes = new Writes();
        for (var s : new ServiceSettings[] {settings(null, null), settings(POD, null), settings(null, NS),
                settings(" ", NS)}) {
            new PodRoleLabeler(s, writes, Runnable::run).mark(true);
        }
        assertEquals(List.of(), writes.values);
    }
}
