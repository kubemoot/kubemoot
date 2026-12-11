package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.nats.NatsConnectionProvider;
import ai.kubemoot.agent.nats.NoClusterBus;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.micrometer.core.instrument.MeterRegistry;
import io.quarkus.runtime.StartupEvent;
import jakarta.enterprise.event.Observes;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.enterprise.inject.Produces;
import jakarta.inject.Singleton;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * Wires the placement code in placement-core to this agent: who the agent is, which placement policy its
 * configuration selects, and how placement reaches the cluster.
 *
 * <p>An agent holds no grant on the cluster buckets (server state, tickets, demand), so every placement object
 * here is built over {@link NoClusterBus}. Every install runs the placement service, and the agent places each
 * call through it ({@code KUBEMOOT_PLACEMENT_SERVICE_URL}, set by the operator on every agent): the service
 * reads the servers, and the agent wakes a model through its own connection on
 * {@code kubemoot.server.model.>}. The code that runs a call on the bound server when the service cannot be
 * reached is a substitute that a later change removes; it is not a mode of the design.</p>
 */
@ApplicationScoped
public class PlacementBeans {

    private static final Logger log = LoggerFactory.getLogger(PlacementBeans.class);

    /** The agent this process runs. */
    @Produces
    @Singleton
    AgentIdentity agentIdentity(AgentProperties props) {
        return new AgentIdentity(props.namespace().orElse(""), props.agentName(), props.crew().orElse(""));
    }

    /** No cluster bucket is reachable from an agent, so no ticket is held here; the service holds them. */
    @Produces
    @ApplicationScoped
    TicketStore ticketStore(NoClusterBus bus, ObjectMapper mapper) {
        return new KvTicketStore(bus, mapper);
    }

    /**
     * Points the server selector at the placement service for the picture of the servers, and at this
     * agent's own connection for waking a model. Without the service the selector reports no state.
     */
    void wireSelector(@Observes StartupEvent event, ServerSelector selector, PlacementClients clients,
                      NatsConnectionProvider nats, ObjectMapper mapper) {
        selector.useLifecycle(new NatsModelLifecycle(nats.link(), mapper, null));
        selector.useStateDocuments(serverDocuments(clients));
    }

    /** The server documents from the placement service, or a refusal that says why there are none. */
    static ServerSelector.StateDocuments serverDocuments(PlacementClients clients) {
        var configured = clients.client();
        if (configured.isEmpty()) {
            return () -> {
                throw new java.io.IOException("no placement service is configured, so the call runs on the "
                        + "model server this agent is bound to");
            };
        }
        PlacementClient client = configured.orElseThrow();
        return () -> {
            var answer = client.get(PlacementClient.API_ROOT + "/servers");
            if (answer.status() != 200 || answer.body() == null || !answer.body().isArray()) {
                throw new java.io.IOException("the placement service answered " + answer.status());
            }
            java.util.List<com.fasterxml.jackson.databind.JsonNode> docs = new java.util.ArrayList<>();
            answer.body().forEach(docs::add);
            return docs;
        };
    }

    /** The placement policy this agent's configuration selects, over the shared ticket manager. */
    @Produces
    @ApplicationScoped
    PlacementPolicy placementPolicy(ServerSelector selector, TicketManager tickets, DemandBoard demand,
                                    AgentProperties props, MeterRegistry registry) {
        PlacementPolicy policy = PlacementPolicies.create(props.scheduler().placementPolicy(),
                new AlgorithmPlacement(selector, tickets, demand), selector,
                PlacementPolicies.shadowRecorder(registry), demand);
        log.info("Placement policy: {}", policy.mode().configName());
        return policy;
    }

    /** Placement for this agent's calls: the placement service when it is configured, else in-process. */
    @Produces
    @ApplicationScoped
    CallPlacement callPlacement(CallPlanner local, PlacementClients clients, ServerSelector selector,
                                AgentIdentity identity, AgentProperties props, ObjectMapper mapper,
                                MeterRegistry registry) {
        var configured = clients.client();
        if (configured.isEmpty()) {
            return local;
        }
        log.info("Placement runs in the placement service at {}", clients.url());
        return new RemoteCallPlanner(configured.orElseThrow(), selector, identity,
                props.scheduler().placementPolicy(), mapper, registry);
    }

    /** The wake-up for a call waiting on capacity: the service's change counter, or the NATS watch in-process. */
    @Produces
    @ApplicationScoped
    CapacitySignal capacitySignal(NatsCapacityWatch local, PlacementClients clients, ObjectMapper mapper) {
        return clients.client().<CapacitySignal>map(c -> new RemoteCapacitySignal(c, mapper)).orElse(local);
    }
}
