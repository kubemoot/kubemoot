package ai.kubemoot.placement;

import io.fabric8.kubernetes.client.KubernetesClient;
import io.fabric8.kubernetes.client.dsl.base.PatchContext;
import io.fabric8.kubernetes.client.dsl.base.PatchType;
import jakarta.annotation.PreDestroy;
import jakarta.inject.Inject;
import jakarta.inject.Singleton;
import java.util.concurrent.atomic.AtomicReference;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.time.Duration;
import java.util.List;
import java.util.function.BooleanSupplier;
import java.util.Optional;
import java.util.concurrent.Executor;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;

/**
 * Keeps the {@value #LABEL} label of this replica's own Pod equal to its role: {@code leader} while
 * it holds the placement lease, absent otherwise. The Service selects on the label, so the Service
 * has exactly the leader as its endpoint while every replica, leader or standby, is Ready.
 *
 * <p>The label follows lease transitions and nothing else: {@link Leadership} says what it is on
 * every step, and a write is made only when the label is not already what was asked, or an earlier
 * write failed (the next step asks again). The write runs on its own thread, so a slow or unreachable
 * API server never delays a lease renewal. A pod's label survives a container restart, so a replica
 * clears it when it first learns it is not the leader. A demoted leader whose removal keeps failing
 * would leave two labelled Pods, so a replica that has labelled itself also removes the label from
 * every other Pod that still carries it, and asks again on the next step until that succeeds. A stale
 * {@code leader} label is only a misroute: {@link LeaderFilter} still answers 503 {@code not_leader}.</p>
 *
 * <p>Without {@code POD_NAME} and {@code POD_NAMESPACE} (a local run) nothing is written.</p>
 */
@Singleton
public class PodRoleLabeler implements Leadership.RoleMarker {

    /** The Pod label the Service selects on. */
    static final String LABEL = "kubemoot.ai/placement-role";
    static final String LEADER = "leader";
    private static final Duration CLOSE_WAIT = Duration.ofSeconds(3);
    private static final Logger log = LoggerFactory.getLogger(PodRoleLabeler.class);

    /** Reads and writes the role label of Pods; a null value removes the label. */
    interface PodPatcher {
        void label(String namespace, String pod, String value);

        /** The names of the Pods of the namespace that carry the leader label. */
        List<String> leaders(String namespace);
    }

    private record Target(String namespace, String pod) { }

    private final Optional<Target> target;
    private final PodPatcher patcher;
    private final Executor executor;
    private final ExecutorService owned;
    private Boolean applied;
    private boolean peersClear;
    private boolean desired;
    private boolean running;
    private final AtomicReference<BooleanSupplier> lease = new AtomicReference<>(() -> true);

    @Inject
    public PodRoleLabeler(ServiceSettings settings, KubernetesClient client) {
        this(settings, patcherFor(client), newExecutor());
    }

    private PodRoleLabeler(ServiceSettings settings, PodPatcher patcher, ExecutorService executor) {
        this(settings, patcher, executor, executor);
    }

    PodRoleLabeler(ServiceSettings settings, PodPatcher patcher, Executor executor) {
        this(settings, patcher, executor, null);
    }

    private PodRoleLabeler(ServiceSettings settings, PodPatcher patcher, Executor executor, ExecutorService owned) {
        this.target = settings.podName().flatMap(pod -> settings.podNamespace().map(ns -> new Target(ns, pod)));
        this.patcher = patcher;
        this.executor = executor;
        this.owned = owned;
    }

    private static ExecutorService newExecutor() {
        return Executors.newSingleThreadExecutor(r -> {
            Thread t = new Thread(r, "placement-role-label");
            t.setDaemon(true);
            return t;
        });
    }

    static PodPatcher patcherFor(KubernetesClient client) {
        return new PodPatcher() {
            @Override
            public void label(String namespace, String pod, String value) {
                client.pods().inNamespace(namespace).withName(pod)
                        .patch(PatchContext.of(PatchType.JSON_MERGE), mergePatch(value));
            }

            @Override
            public List<String> leaders(String namespace) {
                return client.pods().inNamespace(namespace).withLabel(LABEL, LEADER).list().getItems().stream()
                        .map(p -> p.getMetadata().getName()).toList();
            }
        };
    }

    /** The merge patch that sets the label to {@code value}, or removes it when {@code value} is null. */
    static String mergePatch(String value) {
        return "{\"metadata\":{\"labels\":{\"" + LABEL + "\":" + (value == null ? "null" : "\"" + value + "\"") + "}}}";
    }

    @Override
    public void bindLease(BooleanSupplier leading) {
        this.lease.set(leading);
    }

    /** True while the replica still wants the leader role and still holds the lease: checked before each write that depends on it. */
    private boolean leading() {
        return wanted() && lease.get().getAsBoolean();
    }

    @Override
    public void mark(boolean leader) {
        synchronized (this) {
            desired = leader;
            if (target.isEmpty() || running || settled()) {
                return;
            }
            running = true;
        }
        executor.execute(this::drain);
    }

    /** As {@link #mark}, then waits until the label is what was asked, for at most {@code max} (a safety net). */
    @Override
    public void markAndWait(boolean leader, Duration max) {
        mark(leader);
        long deadline = System.nanoTime() + max.toNanos();
        synchronized (this) {
            while (running) {
                long left = deadline - System.nanoTime();
                if (left <= 0) {
                    log.warn("The pod label {} was not written within {}s", LABEL, max.toSeconds());
                    return;
                }
                try {
                    TimeUnit.NANOSECONDS.timedWait(this, left);
                } catch (InterruptedException e) {
                    Thread.currentThread().interrupt();
                    return;
                }
            }
        }
    }

    /** True when the label is what is wanted and, for a leader, no other Pod still carries it. */
    private boolean settled() {
        return Boolean.valueOf(desired).equals(applied) && (!desired || peersClear);
    }

    /** Writes the wanted role until the label matches it, or a write fails (the next step retries). */
    private void drain() {
        try {
            Target pod = target.orElseThrow();
            while (step(pod)) {
                log.debug("Pod label {} followed the lease", LABEL);
            }
        } catch (RuntimeException e) {
            log.warn("Writing the pod label {} failed: {}", LABEL, e.getMessage());
        } finally {
            finish();
        }
    }

    /** One write toward the wanted state; false when nothing is left to do. */
    private boolean step(Target pod) {
        boolean want;
        boolean clearPeers;
        synchronized (this) {
            want = desired;
            clearPeers = Boolean.valueOf(want).equals(applied) && want && !peersClear;
            if (Boolean.valueOf(want).equals(applied) && !clearPeers) {
                return false;
            }
        }
        return clearPeers ? clearStep(pod) : writeStep(pod, want);
    }

    /** Clears the peers and checks the own label; false when the lease was lost midway (the next step settles the role). */
    private boolean clearStep(Target pod) {
        if (!clearOthers(pod)) {
            return false;
        }
        restoreOwn(pod);
        synchronized (this) {
            peersClear = true;
        }
        return true;
    }

    /** Writes the own label; nothing when the lease went before the write (the next step shows the role it has). */
    private boolean writeStep(Target pod, boolean want) {
        if (want && !lease.get().getAsBoolean()) {
            return false;
        }
        patcher.label(pod.namespace(), pod.pod(), want ? LEADER : null);
        log.info("Pod label {} is now {}", LABEL, want ? LEADER : "absent");
        synchronized (this) {
            applied = want;
            peersClear = false;
        }
        return true;
    }

    /**
     * Removes the leader label from every other Pod that carries it: a demoted leader that could not remove
     * its own. The lease and the wanted role are checked before each patch, so a replica that was demoted
     * midway stops instead of stripping the new leader's label; false when it stopped.
     */
    private boolean clearOthers(Target pod) {
        for (String other : patcher.leaders(pod.namespace())) {
            if (other.equals(pod.pod())) {
                continue;
            }
            if (!leading()) {
                return false;
            }
            patcher.label(pod.namespace(), other, null);
            log.warn("Removed the stale {} label from pod {}", LABEL, other);
        }
        return true;
    }

    /** A demoted leader's patch can land after the check; the leader re-reads and puts its own label back if it was stripped. */
    private void restoreOwn(Target pod) {
        if (leading() && !patcher.leaders(pod.namespace()).contains(pod.pod())) {
            patcher.label(pod.namespace(), pod.pod(), LEADER);
            log.warn("Restored the {} label on this pod after a stale leader removed it", LABEL);
        }
    }

    private synchronized boolean wanted() {
        return desired;
    }

    private synchronized void finish() {
        running = false;
        notifyAll();
    }

    /** Lets a write in flight finish, for a few seconds at most, then stops the thread. */
    @PreDestroy
    void close() {
        if (owned == null) {
            return;
        }
        owned.shutdown();
        try {
            if (!owned.awaitTermination(CLOSE_WAIT.toSeconds(), TimeUnit.SECONDS)) {
                owned.shutdownNow();
            }
        } catch (InterruptedException e) {
            owned.shutdownNow();
            Thread.currentThread().interrupt();
        }
    }
}
