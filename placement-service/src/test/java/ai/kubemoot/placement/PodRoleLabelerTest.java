package ai.kubemoot.placement;

import io.fabric8.kubernetes.api.model.Pod;
import io.fabric8.kubernetes.api.model.PodBuilder;
import io.fabric8.kubernetes.client.KubernetesClient;
import io.fabric8.kubernetes.client.server.mock.EnableKubernetesMockClient;
import io.fabric8.kubernetes.client.server.mock.KubernetesMockServer;
import org.junit.jupiter.api.Test;

import java.time.Duration;
import java.util.ArrayList;
import java.util.List;
import java.util.Optional;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.Executor;
import java.util.concurrent.Executors;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The role label on this replica's own Pod: written on a change, retried after a failure, never elsewhere. */
@EnableKubernetesMockClient(crud = true)
class PodRoleLabelerTest {

    private static final String NS = "kubemoot";
    private static final String POD = "placement-abc";

    KubernetesClient client;
    KubernetesMockServer server;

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
        /** The Pods that carry the leader label now, this one included once it is written. */
        final java.util.Set<String> labelled = new java.util.LinkedHashSet<>();
        /** Runs after each write, to stand for something that happens at that moment. */
        java.util.function.Consumer<String> afterWrite = pod -> { };
        int failNext;
        int failListNext;

        @Override
        public List<String> leaders(String namespace) {
            if (failListNext > 0) {
                failListNext--;
                throw new IllegalStateException("API server unreachable");
            }
            return new ArrayList<>(labelled);
        }

        @Override
        public void label(String namespace, String pod, String value) {
            if (failNext > 0) {
                failNext--;
                throw new IllegalStateException("API server unreachable");
            }
            values.add(namespace + "/" + pod + "=" + value);
            if (value == null) {
                labelled.remove(pod);
            } else {
                labelled.add(pod);
            }
            afterWrite.accept(pod);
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

    /** The client reads the Pod, then sends one merge patch: the Role must grant get as well as patch. */
    @Test
    void settingTheLabelReadsThePodThenSendsOneMergePatch() throws InterruptedException {
        client.pods().inNamespace(NS).resource(new PodBuilder().withNewMetadata().withName(POD).withNamespace(NS)
                .endMetadata().build()).create();
        PodRoleLabeler.patcherFor(client).label(NS, POD, "leader");
        assertEquals(3, server.getRequestCount(), "the create, the read and the patch");
        assertEquals("POST", server.takeRequest().getMethod());
        assertEquals("GET", server.takeRequest().getMethod());
        var patch = server.takeRequest();
        assertEquals("PATCH", patch.getMethod());
        assertTrue(patch.getHeader("Content-Type").startsWith("application/merge-patch+json"));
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

    @Test
    void aNewLeaderRemovesTheLabelFromAPeerThatKeptIt() {
        var writes = new Writes();
        writes.labelled.add("placement-old");
        var labeler = new PodRoleLabeler(settings(POD, NS), writes, Runnable::run);
        labeler.mark(true);
        assertEquals(List.of("kubemoot/placement-abc=leader", "kubemoot/placement-old=null"), writes.values);
        assertEquals(java.util.Set.of(POD), writes.labelled);
    }

    @Test
    void aPeerThatKeepsItsLabelIsClearedOnTheNextStepAfterTheFirstTryFails() {
        var writes = new Writes();
        writes.labelled.add("placement-old");
        writes.failListNext = 1;
        var labeler = new PodRoleLabeler(settings(POD, NS), writes, Runnable::run);
        labeler.mark(true);
        assertEquals(List.of("kubemoot/placement-abc=leader"), writes.values, "own label first, peers not yet");
        labeler.mark(true);
        assertEquals(List.of("kubemoot/placement-abc=leader", "kubemoot/placement-old=null"), writes.values);
        labeler.mark(true);
        assertEquals(2, writes.values.size(), "nothing more once the peers are clear");
    }

    @Test
    void aDemotedLeaderWhoseRemovalKeepsFailingIsClearedByTheNewLeader() {
        var oldLeader = new Writes();
        var newLeader = new Writes();
        var old = new PodRoleLabeler(settings("placement-old", NS), oldLeader, Runnable::run);
        old.mark(true);
        oldLeader.failNext = 100;
        old.mark(false);
        assertEquals(List.of("kubemoot/placement-old=leader"), oldLeader.values, "the removal failed");

        newLeader.labelled.add("placement-old");
        new PodRoleLabeler(settings(POD, NS), newLeader, Runnable::run).mark(true);
        assertEquals(List.of("kubemoot/placement-abc=leader", "kubemoot/placement-old=null"), newLeader.values);
    }

    @Test
    void peersAreClearedOnTheFakeApiServer() {
        for (String name : new String[] {"placement-old", POD}) {
            client.pods().inNamespace(NS).resource(new PodBuilder().withNewMetadata().withName(name).withNamespace(NS)
                    .addToLabels(PodRoleLabeler.LABEL, "leader").endMetadata().build()).create();
        }
        new PodRoleLabeler(settings(POD, NS), PodRoleLabeler.patcherFor(client), Runnable::run).mark(true);
        assertNull(client.pods().inNamespace(NS).withName("placement-old").get().getMetadata().getLabels()
                .get(PodRoleLabeler.LABEL));
        assertEquals("leader", client.pods().inNamespace(NS).withName(POD).get().getMetadata().getLabels()
                .get(PodRoleLabeler.LABEL));
    }

    @Test
    void markAndWaitReturnsOnceTheLabelIsWritten() {
        var writes = new Writes();
        var pool = Executors.newSingleThreadExecutor();
        try {
            var labeler = new PodRoleLabeler(settings(POD, NS), writes, pool);
            labeler.markAndWait(true, Duration.ofSeconds(5));
            labeler.markAndWait(false, Duration.ofSeconds(5));
            assertEquals(List.of("kubemoot/placement-abc=leader", "kubemoot/placement-abc=null"), writes.values);
        } finally {
            pool.shutdownNow();
        }
    }

    @Test
    void markAndWaitGivesUpAfterTheBoundWhenTheApiServerHangs() throws InterruptedException {
        var release = new CountDownLatch(1);
        PodRoleLabeler.PodPatcher hangs = new PodRoleLabeler.PodPatcher() {
            @Override
            public void label(String namespace, String pod, String value) {
                try {
                    release.await();
                } catch (InterruptedException e) {
                    Thread.currentThread().interrupt();
                }
            }

            @Override
            public List<String> leaders(String namespace) {
                return List.of();
            }
        };
        var pool = Executors.newSingleThreadExecutor();
        try {
            var labeler = new PodRoleLabeler(settings(POD, NS), hangs, pool);
            long start = System.nanoTime();
            labeler.markAndWait(true, Duration.ofMillis(300));
            long tookMs = (System.nanoTime() - start) / 1_000_000;
            assertTrue(tookMs >= 250 && tookMs < 3000, "waited " + tookMs + "ms");
        } finally {
            release.countDown();
            pool.shutdownNow();
        }
    }

    /** A leader demoted while it clears peers must not strip the label of the replica that took over. */
    @Test
    void aLeaderDemotedMidwayStopsClearingPeers() {
        var writes = new Writes();
        writes.labelled.add("placement-p1");
        writes.labelled.add("placement-p2");
        var holds = new java.util.concurrent.atomic.AtomicBoolean(true);
        var labeler = new PodRoleLabeler(settings(POD, NS), writes, Runnable::run);
        labeler.bindLease(holds::get);
        writes.afterWrite = pod -> {
            if (pod.equals("placement-p1")) {
                holds.set(false); // the lease goes after the first peer
            }
        };
        labeler.mark(true);
        assertEquals(List.of("kubemoot/placement-abc=leader", "kubemoot/placement-p1=null"), writes.values,
                "the second peer, the new leader's, is left alone");
        assertTrue(writes.labelled.contains("placement-p2"));
    }

    @Test
    void aLeaderThatLosesTheLeaseBeforeItsOwnWriteWritesNothing() {
        var writes = new Writes();
        var labeler = new PodRoleLabeler(settings(POD, NS), writes, Runnable::run);
        labeler.bindLease(() -> false);
        labeler.mark(true);
        assertEquals(List.of(), writes.values);
    }

    /** A stale leader's patch that lands after the check strips the new leader's label: the leader puts it back. */
    @Test
    void theLeaderReVerifiesItsOwnLabelAfterClearingAndRestoresIt() {
        var writes = new Writes();
        writes.labelled.add("placement-old");
        var labeler = new PodRoleLabeler(settings(POD, NS), writes, Runnable::run);
        writes.afterWrite = pod -> {
            if (pod.equals("placement-old")) {
                writes.labelled.remove(POD); // the demoted replica's racing patch removed ours
            }
        };
        labeler.mark(true);
        assertEquals(List.of("kubemoot/placement-abc=leader", "kubemoot/placement-old=null",
                "kubemoot/placement-abc=leader"), writes.values);
        assertTrue(writes.labelled.contains(POD));
        assertEquals(1, writes.values.stream().filter(v -> v.endsWith("placement-old=null")).count());
    }
}
