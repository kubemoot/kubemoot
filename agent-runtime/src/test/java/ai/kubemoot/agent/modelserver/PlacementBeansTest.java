package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.nats.NoClusterBus;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** An agent sees the servers only through the placement service, and the cluster bucket is never reached. */
class PlacementBeansTest {

    private static final ObjectMapper M = new ObjectMapper();

    private FakePlacementServer server;

    @BeforeEach
    void setUp() throws Exception {
        server = new FakePlacementServer();
    }

    @AfterEach
    void tearDown() {
        server.close();
    }

    @Test
    void theServersComeFromTheServiceAndStaleOnesAreDropped() throws Exception {
        server.on("GET", "/placement/v1/servers", FakePlacementServer.Reply.json(200,
                "[{\"name\":\"rig0\",\"endpoint\":\"http://rig0\",\"ready\":true},"
                        + "{\"name\":\"ghost\",\"endpoint\":\"http://g\",\"lastProbedAt\":\"2020-01-01T00:00:00Z\"}]"));
        var clients = new PlacementClients(Optional.of(server.url()), M);
        var selector = new ServerSelector(new NoClusterBus(), M, null, null, null);
        selector.useStateDocuments(PlacementBeans.serverDocuments(clients, M));

        assertEquals(java.util.List.of("rig0"), selector.readState().stream().map(ServerState::name).toList());
        assertTrue(selector.lastReadError().isEmpty());
    }

    @Test
    void anAnswerThatIsNotTheListMeansNoState() {
        server.on("GET", "/placement/v1/servers", FakePlacementServer.Reply.json(503, "{\"code\":\"not_leader\"}"));
        var clients = new PlacementClients(Optional.of(server.url()), M);
        var selector = new ServerSelector(new NoClusterBus(), M, null, null, null);
        selector.useStateDocuments(PlacementBeans.serverDocuments(clients, M));

        assertTrue(selector.readState().isEmpty());
        assertTrue(selector.lastReadError().isPresent());
    }

    @Test
    void withoutAServiceThereIsNoStateAndTheReasonSaysTheCallRunsOnTheBoundServer() throws Exception {
        var clients = new PlacementClients(Optional.empty(), M);
        var source = PlacementBeans.serverDocuments(clients, M);
        var e = assertThrows(IOException.class, source::read);
        assertTrue(e.getMessage().contains("bound to"));

        var selector = new ServerSelector(new NoClusterBus(), M, null, null, null);
        selector.useStateDocuments(source);
        assertTrue(selector.readState().isEmpty());
    }

    @Test
    void theClusterBusHasNoConnection() {
        var bus = new NoClusterBus();
        assertFalse(bus.isAvailable());
        assertNull(bus.getConnection());
    }
}
