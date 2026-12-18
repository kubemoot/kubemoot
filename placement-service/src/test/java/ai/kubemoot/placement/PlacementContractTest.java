package ai.kubemoot.placement;

import ai.kubemoot.agent.modelserver.PlacementWire;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
import jakarta.ws.rs.DELETE;
import jakarta.ws.rs.GET;
import jakarta.ws.rs.POST;
import jakarta.ws.rs.Path;
import jakarta.ws.rs.core.Response;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.io.File;
import java.io.IOException;
import java.lang.reflect.Method;
import java.util.Map;
import java.util.Set;
import java.util.TreeSet;
import java.util.concurrent.TimeUnit;

import static ai.kubemoot.placement.PlacementFixture.MODEL;
import static ai.kubemoot.placement.PlacementFixture.SERVER;
import static ai.kubemoot.placement.PlacementFixture.body;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * The routes this service serves are the routes of the placement contract,
 * {@code placement-core/contract/placement-v1.openapi.json}, which the agent sidecar tests its client
 * against. The service is the truth: a route added or removed here fails until the contract follows, and
 * every answer the service gives is a status the contract lists for its route.
 *
 * <p>Neither module has an OpenAPI library, so the contract is read as JSON: the routes and statuses are
 * compared, and each answer carries the properties its schema requires.</p>
 */
class PlacementContractTest {

    private static final String CONTRACT = "../placement-core/contract/placement-v1.openapi.json";
    private static final String ROOT = "/placement/v1";
    private static final String CAPACITY_AWAIT = "/capacity/await";
    private static final String THREAD_PLAN = "/threads/{threadId}/plan";
    private static final String THREAD_TAKE = "/threads/{threadId}/take";
    private static final ObjectMapper M = new ObjectMapper();

    private JsonNode contract;
    private PlacementFixture f;
    private PlacementResource api;

    @BeforeEach
    void setUp() throws IOException {
        contract = M.readTree(new File(CONTRACT));
        f = new PlacementFixture();
        f.publishWarmServer();
        api = f.resource;
    }

    @Test
    void theContractIsForTheRootTheServiceServesUnder() {
        assertEquals(ROOT, PlacementResource.class.getAnnotation(Path.class).value());
        assertEquals(ROOT, contract.path("servers").path(0).path("url").asText());
    }

    @Test
    void theRoutesTheServiceServesAreTheContractsRoutes() {
        assertEquals(contractRoutes(), serviceRoutes());
    }

    private Set<String> contractRoutes() {
        Set<String> routes = new TreeSet<>();
        contract.path("paths").fields().forEachRemaining(path ->
                path.getValue().fieldNames().forEachRemaining(method ->
                        routes.add(method.toUpperCase() + " " + path.getKey())));
        return routes;
    }

    private static Set<String> serviceRoutes() {
        Set<String> routes = new TreeSet<>();
        for (Method m : PlacementResource.class.getDeclaredMethods()) {
            String verb = verbOf(m);
            if (verb != null) {
                Path path = m.getAnnotation(Path.class);
                routes.add(verb + " " + (path == null ? "" : path.value()));
            }
        }
        return routes;
    }

    private static String verbOf(Method m) {
        if (m.isAnnotationPresent(GET.class)) {
            return "GET";
        }
        if (m.isAnnotationPresent(POST.class)) {
            return "POST";
        }
        return m.isAnnotationPresent(DELETE.class) ? "DELETE" : null;
    }

    @Test
    void theContractsRequestExampleIsARequestTheServiceReads() {
        for (JsonNode example : contract.path("components").path("schemas").path("PlaceRequest").path("examples")) {
            assertEquals(example.path("models").get(0).path("name").asText(),
                    PlacementWire.requestFrom(example).models().get(0).name());
            assertEquals(example.path("maxOutputTokens").asLong(), PlacementWire.requestFrom(example).maxOutputTokens());
        }
        assertTrue(contract.path("components").path("schemas").path("PlaceRequest").path("examples").size() > 0);
    }

    // ---- the statuses and bodies of each answer ----

    /** Fails unless the contract lists the response's status for the route, and its body has the required properties. */
    private void conforms(String method, String route, Response response) {
        JsonNode answers = contract.path("paths").path(route).path(method.toLowerCase()).path("responses");
        String status = String.valueOf(response.getStatus());
        assertTrue(answers.has(status), method + " " + route + " answered " + status + ", which the contract lacks");
        String ref = answers.path(status).path("content").path("application/json").path("schema").path("$ref")
                .asText("");
        if (!ref.isEmpty()) {
            requireProperties(ref.substring(ref.lastIndexOf('/') + 1), (JsonNode) response.getEntity());
        }
    }

    private void requireProperties(String schema, JsonNode entity) {
        for (JsonNode name : contract.path("components").path("schemas").path(schema).path("required")) {
            assertTrue(entity.has(name.asText()), schema + " lacks its required property " + name.asText());
        }
    }

    @Test
    void placeAnswersTheStatusesTheContractLists() {
        conforms("POST", "/place", api.place(body("a")));
        conforms("POST", "/place", api.place(body("b", "t", "huge:405b", 400_000, 100, true)));
        f.publishServer(SERVER, 12_000, 2, Map.of(MODEL, 10_000L), Map.of(MODEL, 10_000L, "other:8b", 8_000L), 8_192);
        conforms("POST", "/place", api.place(body("c", "t", "other:8b", 8_000, 100, false)));
    }

    @Test
    void theThreadRoutesAnswerTheStatusesTheContractLists() {
        ObjectNode plan = body("planner", "thread-1", MODEL, 10_000, 500, true);
        plan.putArray("candidates").add(MODEL);
        conforms("POST", THREAD_PLAN, api.plan("thread-1", plan));
        conforms("POST", THREAD_TAKE, api.take("thread-1", PlacementFixture.identity("planner")));
        conforms("POST", THREAD_TAKE, api.take("thread-1", PlacementFixture.identity("planner")));
        conforms("DELETE", "/threads/{threadId}", api.releaseThread("thread-1", "crew-ns", "pilot", "planner"));
        conforms("POST", "/threads/{threadId}/call-started",
                api.callStarted("t", PlacementFixture.identity("a").put("model", MODEL)));
    }

    @Test
    void theBookkeepingRoutesAnswerTheStatusesTheContractLists() {
        String ticket = ((JsonNode) api.place(body("a")).getEntity()).path("ticket").path("ticketId").asText();
        conforms("POST", "/release", api.release(PlacementFixture.M.createObjectNode().put("ticket", ticket)));
        conforms("POST", "/waits", api.waits(PlacementFixture.identity("a").put("model", MODEL).put("active", true)));
        conforms("POST", "/outcomes", api.outcomes(PlacementFixture.M.createObjectNode().put("server", SERVER)
                .put("model", MODEL).put("durationMs", 10).put("ok", true)));
        conforms("POST", "/failures", api.failures(PlacementFixture.M.createObjectNode().put("server", SERVER)));
        conforms("POST", "/residency", api.residency(PlacementFixture.M.createObjectNode().put("server", SERVER)
                .put("model", MODEL).put("footprintMiB", 10_000)));
    }

    @Test
    void theReadRoutesAnswerTheStatusesTheContractLists() throws Exception {
        conforms("GET", "/capacity", api.capacity());
        ObjectNode await = PlacementFixture.M.createObjectNode().put("seen", 0).put("maxWaitMs", 50);
        conforms("POST", CAPACITY_AWAIT, api.awaitCapacity(await).toCompletableFuture().get(2, TimeUnit.SECONDS));
        conforms("GET", "/servers", api.servers());
        conforms("GET", "/tickets", api.tickets());
    }
}
