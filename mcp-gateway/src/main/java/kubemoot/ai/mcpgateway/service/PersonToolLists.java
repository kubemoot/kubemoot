package kubemoot.ai.mcpgateway.service;

import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import kubemoot.ai.mcpgateway.model.CallerCredentialConfig;
import kubemoot.ai.mcpgateway.model.CallerIdentity;
import kubemoot.ai.mcpgateway.model.ToolRequirement;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Schedulers;

import java.time.Clock;
import java.time.Duration;
import java.time.Instant;
import java.util.Comparator;
import java.util.HashSet;
import java.util.Map;
import java.util.Objects;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import java.util.function.BooleanSupplier;

/**
 * Which tools of one server one person may use, asked of the server with that person's own token.
 *
 * <p>For a server in caller-credential mode {@code Required} the answer is the server's own
 * {@code tools/list} given to the person's token (see {@link CallerCredentialCaller#listTools}),
 * so the service that knows the entitlement decides. A person with no token, or whose token every
 * endpoint refuses, gets none of the server's tools. The shared list is never the answer for a
 * person, whatever failed.</p>
 *
 * <p>Who the person is comes from the lease: the credential broker answers only for the
 * conversation's real owner, so a conversation id and principal id that do not belong together
 * get no token and so no tools. Every request leases first; the cache is consulted only after the
 * lease was granted, so a cached answer is only ever returned to the person it was made for.</p>
 *
 * <p>The answers are kept in memory per (server, principal id), the principal id being the keyed
 * hash the lease verified and never a token. An entry serves until the configured time, is
 * refreshed in the background once half of it has passed, belongs to the token it was asked
 * with (a token that was renewed or replaced misses), and is dropped when the broker says the
 * person's connection is gone. At most the configured number are kept.</p>
 *
 * <p>The person's tools are the registered tools (the list read at registration, with the gateway's
 * description overrides) whose names the server returned for their token. A tool the server returns
 * that was not registered is not offered, since a call to it would not be routed; the server's own
 * schema is not used in place of the registered one.</p>
 */
public class PersonToolLists {

    private static final Logger log = LoggerFactory.getLogger(PersonToolLists.class);

    /** The server and the person an entry is for. */
    record Key(String serverId, String principalId) { }

    /** One cached answer, and the token it was asked with (its end time) so another token does not reuse it. */
    record Entry(Set<String> names, Instant fetchedAt, Instant tokenExpiresAt) { }

    private final CredentialLeaseClient leases;
    private final CallerCredentialCaller caller;
    private final Duration ttl;
    private final int maxEntries;
    private final Clock clock;
    private final Map<Key, Entry> entries = new ConcurrentHashMap<>();
    private final Set<Key> refreshing = ConcurrentHashMap.newKeySet();

    public PersonToolLists(McpGatewayProperties.PersonTools settings, CallerCredentialCaller caller, Clock clock) {
        this.leases = caller.leases();
        this.caller = caller;
        this.ttl = settings.getTtl();
        this.maxEntries = settings.getMaxEntries();
        this.clock = clock;
    }

    /**
     * The names of the server's tools this person may use: the server's answer to their token,
     * less any tool whose declared scopes their connection was not granted.
     *
     * @param primaryUrl the server's own endpoint, as registered
     * @return the names; empty when the person has no token, is refused, or could not be asked and
     *         nothing earlier is known
     */
    public Mono<Set<String>> allowedTools(String serverId, String primaryUrl, CallerCredentialConfig config,
                                          CallerIdentity who) {
        return leases.lease(config, who).flatMap(lease -> switch (lease) {
            case CredentialLeaseClient.Denied denied -> {
                if (denied.reason() != CredentialLeaseClient.Reason.UNAVAILABLE) {
                    evict(new Key(serverId, who.principalId()));
                }
                yield Mono.just(Set.<String>of());
            }
            case CredentialLeaseClient.Granted granted ->
                upstreamNames(new Key(serverId, who.principalId()), primaryUrl, config, granted)
                    .map(names -> meetingRequirements(names, config, granted));
        });
    }

    private Mono<Set<String>> upstreamNames(Key key, String primaryUrl, CallerCredentialConfig config,
                                            CredentialLeaseClient.Granted granted) {
        Instant now = clock.instant();
        Entry held = entries.get(key);
        Instant tokenEnd = granted.token().expiresAt();
        if (held != null && sameToken(held, tokenEnd) && now.isBefore(held.fetchedAt().plus(ttl))) {
            if (!now.isBefore(held.fetchedAt().plus(ttl.dividedBy(2)))) {
                refreshInBackground(key, primaryUrl, config, granted);
            }
            return Mono.just(held.names());
        }
        return fetch(key, primaryUrl, config, granted, () -> true)
            .switchIfEmpty(Mono.fromSupplier(() -> servedAfterFailure(key, held, now, tokenEnd)));
    }

    /** True when the entry was asked with this very token: both have an end time and it is the same. */
    private static boolean sameToken(Entry held, Instant tokenEnd) {
        return tokenEnd != null && Objects.equals(held.tokenExpiresAt(), tokenEnd);
    }

    /**
     * What the person keeps when the server cannot say: the earlier answer for this same person,
     * server and token, while it is under twice the time old; never anything else. A person who
     * connected another account since gets nothing from the old answer.
     */
    private Set<String> servedAfterFailure(Key key, Entry held, Instant now, Instant tokenEnd) {
        if (held != null && sameToken(held, tokenEnd) && now.isBefore(held.fetchedAt().plus(ttl.multipliedBy(2)))) {
            return held.names();
        }
        entries.remove(key);
        return Set.of();
    }

    /**
     * Asks the server and keeps a given answer while {@code keep} says it still should be kept (a
     * background refresh that was cancelled by an eviction must not put the entry back); the names, or
     * empty when it could not say.
     */
    private Mono<Set<String>> fetch(Key key, String primaryUrl, CallerCredentialConfig config,
                                    CredentialLeaseClient.Granted granted, BooleanSupplier keep) {
        return caller.listTools(primaryUrl, config, granted).flatMap(listing -> switch (listing) {
            case CallerCredentialCaller.Listed listed -> Mono.just(remember(key, listed.names(), granted, keep));
            case CallerCredentialCaller.NoAccess none -> Mono.just(remember(key, Set.<String>of(), granted, keep));
            case CallerCredentialCaller.ListFailed failed -> Mono.empty();
        });
    }

    /** Keeps the answer unless it was cancelled, or the token has no end time (then no later request can tell it from another token). */
    private Set<String> remember(Key key, Set<String> names, CredentialLeaseClient.Granted granted,
                                 BooleanSupplier keep) {
        Instant tokenEnd = granted.token().expiresAt();
        if (tokenEnd != null && keep.getAsBoolean()) {
            entries.put(key, new Entry(Set.copyOf(names), clock.instant(), tokenEnd));
            prune();
        }
        return names;
    }

    private void refreshInBackground(Key key, String primaryUrl, CallerCredentialConfig config,
                                     CredentialLeaseClient.Granted granted) {
        if (!refreshing.add(key)) {
            return;
        }
        fetch(key, primaryUrl, config, granted, () -> refreshing.contains(key))
            .subscribeOn(Schedulers.boundedElastic())
            .doFinally(signal -> refreshing.remove(key))
            .subscribe(names -> { }, e -> log.warn("Refreshing a person's tool list failed: {}",
                e.getClass().getSimpleName()));
    }

    /** The names less each tool whose declared scopes the person's connection was not granted. */
    private static Set<String> meetingRequirements(Set<String> names, CallerCredentialConfig config,
                                                   CredentialLeaseClient.Granted granted) {
        if (config.toolRequirements().isEmpty()) {
            return names;
        }
        Set<String> kept = new HashSet<>(names);
        for (ToolRequirement requirement : config.toolRequirements()) {
            if (!requirement.metBy(granted.scopes())) {
                kept.remove(requirement.tool());
            }
        }
        return kept;
    }

    /** Drops what a person's connection ended for, and cancels a refresh in flight for it. */
    private void evict(Key key) {
        entries.remove(key);
        refreshing.remove(key);
    }

    /** Drops every answer for a server that was unregistered or whose credential setting changed. */
    public void evictServer(String serverId) {
        entries.keySet().removeIf(key -> key.serverId().equals(serverId));
        refreshing.removeIf(key -> key.serverId().equals(serverId));
    }

    /** Keeps at most the configured number: the answers past their time go first, then the oldest. */
    private void prune() {
        if (entries.size() <= maxEntries) {
            return;
        }
        Instant now = clock.instant();
        entries.entrySet().removeIf(e -> !now.isBefore(e.getValue().fetchedAt().plus(ttl)));
        while (entries.size() > maxEntries) {
            entries.entrySet().stream().min(Comparator.comparing(e -> e.getValue().fetchedAt()))
                .ifPresent(oldest -> entries.remove(oldest.getKey()));
        }
    }

    /** How many answers are held; for tests and metrics. */
    int size() {
        return entries.size();
    }
}
