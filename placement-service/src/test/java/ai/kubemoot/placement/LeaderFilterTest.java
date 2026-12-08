package ai.kubemoot.placement;

import com.fasterxml.jackson.databind.ObjectMapper;
import jakarta.inject.Provider;
import jakarta.ws.rs.container.ContainerRequestContext;
import jakarta.ws.rs.core.Response;
import jakarta.ws.rs.core.UriInfo;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/**
 * The filter is built during native static init, so it must not touch Leadership (and through it the
 * settings) until a request arrives.
 */
class LeaderFilterTest {

    @SuppressWarnings("unchecked")
    private final Provider<Leadership> provider = mock(Provider.class);
    private final Leadership leadership = mock(Leadership.class);

    private ContainerRequestContext request(String path) {
        ContainerRequestContext ctx = mock(ContainerRequestContext.class);
        UriInfo uri = mock(UriInfo.class);
        when(ctx.getUriInfo()).thenReturn(uri);
        when(uri.getPath()).thenReturn(path);
        return ctx;
    }

    @Test
    void constructionDoesNotResolveLeadership() {
        new LeaderFilter(provider, new ObjectMapper());
        verify(provider, never()).get();
    }

    @Test
    void aNonLeaderAnswers503NotLeaderOnPlacementPaths() {
        when(provider.get()).thenReturn(leadership);
        when(leadership.isLeader()).thenReturn(false);
        for (String path : new String[] {"placement/v1/place", "/placement/v1/capacity"}) {
            ContainerRequestContext ctx = request(path);
            new LeaderFilter(provider, new ObjectMapper()).filter(ctx);
            ArgumentCaptor<Response> response = ArgumentCaptor.forClass(Response.class);
            verify(ctx).abortWith(response.capture());
            assertEquals(503, response.getValue().getStatus(), path);
            assertEquals("not_leader", ((com.fasterxml.jackson.databind.JsonNode) response.getValue().getEntity())
                    .get("code").asText());
        }
    }

    @Test
    void aLeaderAndOtherPathsPassThrough() {
        when(provider.get()).thenReturn(leadership);
        when(leadership.isLeader()).thenReturn(true);
        ContainerRequestContext leaderCtx = request("placement/v1/place");
        new LeaderFilter(provider, new ObjectMapper()).filter(leaderCtx);
        verify(leaderCtx, never()).abortWith(any());

        when(leadership.isLeader()).thenReturn(false);
        ContainerRequestContext other = request("q/health/live");
        new LeaderFilter(provider, new ObjectMapper()).filter(other);
        verify(other, never()).abortWith(any());
    }
}
