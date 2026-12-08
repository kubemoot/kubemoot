package ai.kubemoot.placement;

import jakarta.enterprise.context.ApplicationScoped;
import jakarta.inject.Inject;
import org.eclipse.microprofile.config.inject.ConfigProperty;

import java.time.Duration;
import java.util.Optional;

/**
 * The service's settings. Empty strings are read as absent, so an unset {@code NATS_USER} is no user.
 *
 * <p>{@code leaseSeconds} must equal the TTL of the leader bucket the chart provisions: the bucket
 * removes a lease that is not renewed after that long, and a leader steps down after two thirds of
 * it, so the old leader has always stopped before a new one can take over.</p>
 */
@ApplicationScoped
public class ServiceSettings {

    private final Optional<String> natsUrl;
    private final String holderId;
    private final Duration lease;
    private final Duration ticketTtl;
    private final String defaultPolicy;
    private final Optional<String> podName;
    private final Optional<String> podNamespace;

    @Inject
    public ServiceSettings(@ConfigProperty(name = "kubemoot.placement.nats.url") Optional<String> natsUrl,
                           @ConfigProperty(name = "kubemoot.placement.holder-id", defaultValue = "placement-local")
                           String holderId,
                           @ConfigProperty(name = "kubemoot.placement.lease-seconds", defaultValue = "15")
                           int leaseSeconds,
                           @ConfigProperty(name = "kubemoot.placement.ticket-ttl-seconds", defaultValue = "600")
                           int ticketTtlSeconds,
                           @ConfigProperty(name = "kubemoot.placement.default-policy", defaultValue = "learned")
                           String defaultPolicy,
                           @ConfigProperty(name = "kubemoot.placement.pod-name") Optional<String> podName,
                           @ConfigProperty(name = "kubemoot.placement.pod-namespace") Optional<String> podNamespace) {
        this(natsUrl, holderId, Duration.ofSeconds(Math.max(3, leaseSeconds)),
                Duration.ofSeconds(Math.max(10, ticketTtlSeconds)), defaultPolicy, podName, podNamespace);
    }

    ServiceSettings(Optional<String> natsUrl, String holderId, Duration lease, Duration ticketTtl, String defaultPolicy) {
        this(natsUrl, holderId, lease, ticketTtl, defaultPolicy, Optional.empty(), Optional.empty());
    }

    ServiceSettings(Optional<String> natsUrl, String holderId, Duration lease, Duration ticketTtl, String defaultPolicy,
                    Optional<String> podName, Optional<String> podNamespace) {
        this.podName = podName.filter(s -> !s.isBlank());
        this.podNamespace = podNamespace.filter(s -> !s.isBlank());
        this.natsUrl = natsUrl.filter(s -> !s.isBlank());
        this.holderId = holderId;
        this.lease = lease;
        this.ticketTtl = ticketTtl;
        this.defaultPolicy = defaultPolicy;
    }

    /** Settings for tests. */
    static ServiceSettings forTest(String holderId, Duration lease, Duration ticketTtl) {
        return new ServiceSettings(Optional.empty(), holderId, lease,
                ticketTtl, "algorithm");
    }

    public Optional<String> natsUrl() {
        return natsUrl;
    }

    /** This replica's name, written into the lease and onto every ticket it claims. */
    public String holderId() {
        return holderId;
    }

    /** How long a lease holds without a renewal. */
    public Duration lease() {
        return lease;
    }

    /** How long a ticket whose holder never released it stays before it is dropped. */
    public Duration ticketTtl() {
        return ticketTtl;
    }

    /** This pod's name (the downward API), when the service runs in a pod. */
    public Optional<String> podName() {
        return podName;
    }

    /** This pod's namespace (the downward API), when the service runs in a pod. */
    public Optional<String> podNamespace() {
        return podNamespace;
    }

    /** The placement policy used for a caller that names none. */
    public String defaultPolicy() {
        return defaultPolicy;
    }
}
