package ai.kubemoot.placement;

import com.fasterxml.jackson.databind.ObjectMapper;
import jakarta.inject.Inject;
import jakarta.ws.rs.container.ContainerRequestContext;
import jakarta.ws.rs.container.ContainerRequestFilter;
import jakarta.ws.rs.core.MediaType;
import jakarta.ws.rs.core.Response;
import jakarta.ws.rs.ext.Provider;

/**
 * Only the leader answers placement requests. A standby, or a leader that has not renewed its lease
 * within the fence, answers 503 {@code not_leader}; the service only routes to the Ready leader, so
 * this answers the request that arrives in the moments around a handover. A caller treats 503 as
 * "service unavailable" and falls back.
 *
 * <p>Quarkus REST creates provider instances while the native image is built (static init), so the
 * filter holds a {@link jakarta.inject.Provider} and looks {@link Leadership} up on the first request. A
 * {@code Leadership} created at static init would read {@link ServiceSettings} then and freeze the
 * build machine's values into the image instead of the pod's environment.</p>
 */
@Provider
public class LeaderFilter implements ContainerRequestFilter {

    private static final String PREFIX = "placement/v1";

    private final jakarta.inject.Provider<Leadership> leadership;
    private final ObjectMapper mapper;

    @Inject
    public LeaderFilter(jakarta.inject.Provider<Leadership> leadership, ObjectMapper mapper) {
        this.leadership = leadership;
        this.mapper = mapper;
    }

    @Override
    public void filter(ContainerRequestContext request) {
        String path = request.getUriInfo().getPath();
        boolean placement = path.startsWith(PREFIX) || path.startsWith("/" + PREFIX);
        if (placement && !leadership.get().isLeader()) {
            var body = mapper.createObjectNode();
            body.put("code", "not_leader");
            body.put("reason", "this replica is not the placement leader");
            request.abortWith(Response.status(Response.Status.SERVICE_UNAVAILABLE)
                    .type(MediaType.APPLICATION_JSON).entity(body).build());
        }
    }
}
