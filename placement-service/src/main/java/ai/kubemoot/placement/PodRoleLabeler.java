package ai.kubemoot.placement;

import io.fabric8.kubernetes.client.KubernetesClient;
import io.fabric8.kubernetes.client.dsl.base.PatchContext;
import io.fabric8.kubernetes.client.dsl.base.PatchType;
import jakarta.annotation.PreDestroy;
import jakarta.inject.Inject;
import jakarta.inject.Singleton;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.util.Optional;
import java.util.concurrent.Executor;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/**
 * Keeps the {@value #LABEL} label of this replica's own Pod equal to its role: {@code leader} while
 * it holds the placement lease, absent otherwise. The Service selects on the label, so the Service
 * has exactly the leader as its endpoint while every replica, leader or standby, is Ready.
 *
 * <p>The label follows lease transitions and nothing else: {@link Leadership} says what it is on
 * every step, and a write is made only when the label is not already what was asked, or an earlier
 * write failed (the next step asks again). The write runs on its own thread, so a slow or unreachable
 * API server never delays a lease renewal. A pod's label survives a container restart, so a replica
 * clears it when it first learns it is not the leader. A stale {@code leader} label is only a
 * misroute: {@link LeaderFilter} still answers 503 {@code not_leader}.</p>
 *
 * <p>Without {@code POD_NAME} and {@code POD_NAMESPACE} (a local run) nothing is written.</p>
 */
@Singleton
public class PodRoleLabeler implements Leadership.RoleMarker {

    /** The Pod label the Service selects on. */
    static final String LABEL = "kubemoot.ai/placement-role";
    static final String LEADER = "leader";
    private static final Logger log = LoggerFactory.getLogger(PodRoleLabeler.class);

    /** Writes one label value onto one Pod; a null value removes the label. */
    interface PodPatcher {
        void label(String namespace, String pod, String value);
    }

    private record Target(String namespace, String pod) { }

    private final Optional<Target> target;
    private final PodPatcher patcher;
    private final Executor executor;
    private final ExecutorService owned;
    private Boolean applied;
    private boolean desired;
    private boolean running;

    @Inject
    public PodRoleLabeler(ServiceSettings settings, KubernetesClient client) {
        this(settings, patcherFor(client), newExecutor());
    }

    private PodRoleLabeler(ServiceSettings settings, PodPatcher patcher, ExecutorService executor) {
        this(settings, patcher, (Executor) executor, executor);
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
        return (namespace, pod, value) -> client.pods().inNamespace(namespace).withName(pod)
                .patch(PatchContext.of(PatchType.JSON_MERGE), mergePatch(value));
    }

    /** The merge patch that sets the label to {@code value}, or removes it when {@code value} is null. */
    static String mergePatch(String value) {
        return "{\"metadata\":{\"labels\":{\"" + LABEL + "\":" + (value == null ? "null" : "\"" + value + "\"") + "}}}";
    }

    @Override
    public void mark(boolean leader) {
        synchronized (this) {
            desired = leader;
            if (target.isEmpty() || running || Boolean.valueOf(leader).equals(applied)) {
                return;
            }
            running = true;
        }
        executor.execute(this::drain);
    }

    /** Writes the wanted role until the label matches it, or a write fails (the next step retries). */
    private void drain() {
        try {
            Target pod = target.orElseThrow();
            for (boolean want = wanted(); !Boolean.valueOf(want).equals(appliedNow()); want = wanted()) {
                patcher.label(pod.namespace(), pod.pod(), want ? LEADER : null);
                setApplied(want);
                log.info("Pod label {} is now {}", LABEL, want ? LEADER : "absent");
            }
        } catch (RuntimeException e) {
            log.warn("Writing the pod label {} failed: {}", LABEL, e.getMessage());
        } finally {
            finish();
        }
    }

    private synchronized boolean wanted() {
        return desired;
    }

    private synchronized Boolean appliedNow() {
        return applied;
    }

    private synchronized void setApplied(boolean value) {
        applied = value;
    }

    private synchronized void finish() {
        running = false;
    }

    @PreDestroy
    void close() {
        if (owned != null) {
            owned.shutdown();
        }
    }
}
