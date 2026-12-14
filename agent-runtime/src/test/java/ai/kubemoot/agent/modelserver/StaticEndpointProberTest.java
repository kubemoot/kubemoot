package ai.kubemoot.agent.modelserver;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;

import java.net.InetSocketAddress;
import java.net.http.HttpClient;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.time.Duration;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.CountDownLatch;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * {@link StaticEndpointProber} against a real HTTP server on a loopback port that answers the
 * way each engine does. No live model: the fake serves only what the engine serves.
 *
 * Ollama answers /v1/models with the downloaded models and 404s a path it lacks; vLLM answers
 * it with the served models plus max_model_len and 404s /api/ps and /api/tags. The probe must
 * give the same answer on both because it asks only /v1/models.
 */
class StaticEndpointProberTest {

    private static final String MODEL = "qwen3:8b";
    private static final String VLLM_MODEL = "Qwen/Qwen3-8B";
    private static final String MODELS_PATH = "/v1/models";
    private static final String NOTHING_LISTENING = "http://127.0.0.1:1/v1";

    private static final String OLLAMA_LIST = """
            {"object":"list","data":[
              {"id":"qwen3:8b","object":"model","created":1752000000,"owned_by":"library"},
              {"id":"llama3.2:3b","object":"model","created":1752000001,"owned_by":"library"}]}
            """;
    private static final String VLLM_LIST = """
            {"object":"list","data":[
              {"id":"Qwen/Qwen3-8B","object":"model","created":1752000000,"owned_by":"vllm",
               "root":"Qwen/Qwen3-8B","max_model_len":32768}]}
            """;

    private final List<String> requested = new CopyOnWriteArrayList<>();
    private HttpServer server;

    @AfterEach
    void stop() {
        if (server != null) {
            server.stop(0);
        }
    }

    /** A fake server answering {@code body} on /v1/models and 404 on every other path. */
    private String serve(int status, String body) throws Exception {
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", exchange -> {
            requested.add(exchange.getRequestURI().getPath());
            boolean listing = MODELS_PATH.equals(exchange.getRequestURI().getPath());
            byte[] out = (listing ? body : "{\"error\":\"not found\"}").getBytes(StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(listing ? status : 404, out.length);
            exchange.getResponseBody().write(out);
            exchange.close();
        });
        server.start();
        return "http://127.0.0.1:" + server.getAddress().getPort() + "/v1";
    }

    private static StaticEndpointProber prober() {
        return new StaticEndpointProber(new ObjectMapper(), HttpClient.newHttpClient());
    }

    @Test
    void ollamaShapedServerListingTheModelServesIt() throws Exception {
        String base = serve(200, OLLAMA_LIST);

        assertEquals(StaticEndpointProber.Serving.SERVES, prober().serves(base, MODEL));
    }

    @Test
    void vllmShapedServerListingTheModelServesIt() throws Exception {
        String base = serve(200, VLLM_LIST);

        assertEquals(StaticEndpointProber.Serving.SERVES, prober().serves(base, VLLM_MODEL));
    }

    @Test
    void theProbeAsksOnlyTheOpenAiModelList() throws Exception {
        String base = serve(200, VLLM_LIST);

        prober().serves(base, VLLM_MODEL);

        assertEquals(List.of(MODELS_PATH), requested,
                "no Ollama-only path (/api/ps, /api/tags) may be called on any engine");
    }

    @Test
    void aReachableServerThatDoesNotListTheModelIsNotListed() throws Exception {
        String base = serve(200, VLLM_LIST);

        assertEquals(StaticEndpointProber.Serving.NOT_LISTED, prober().serves(base, MODEL));
    }

    @Test
    void aTrailingSlashOnTheBaseUrlIsTolerated() throws Exception {
        String base = serve(200, OLLAMA_LIST);

        assertEquals(StaticEndpointProber.Serving.SERVES, prober().serves(base + "/", MODEL));
        assertTrue(requested.stream().allMatch(MODELS_PATH::equals));
    }

    @Test
    void anErrorStatusIsUnreachable() throws Exception {
        String base = serve(500, "{\"error\":\"boom\"}");

        assertEquals(StaticEndpointProber.Serving.UNREACHABLE, prober().serves(base, MODEL));
    }

    @Test
    void aBodyThatIsNotAModelListIsUnreachable() throws Exception {
        assertEquals(StaticEndpointProber.Serving.UNREACHABLE,
                prober().serves(serve(200, "not json at all"), MODEL));
        server.stop(0);
        assertEquals(StaticEndpointProber.Serving.UNREACHABLE,
                prober().serves(serve(200, "{\"models\":[]}"), MODEL),
                "an Ollama-native body without data is not an OpenAI model list");
    }

    @Test
    void aServerThatIsDownIsUnreachable() throws Exception {
        String base = serve(200, OLLAMA_LIST);
        server.stop(0);

        assertEquals(StaticEndpointProber.Serving.UNREACHABLE, prober().serves(base, MODEL));
    }

    @Test
    void missingInputsAreUnreachableWithoutACall() {
        assertEquals(StaticEndpointProber.Serving.UNREACHABLE, prober().serves(null, MODEL));
        assertEquals(StaticEndpointProber.Serving.UNREACHABLE, prober().serves(" ", MODEL));
        assertEquals(StaticEndpointProber.Serving.UNREACHABLE, prober().serves(NOTHING_LISTENING, null));
        assertEquals(StaticEndpointProber.Serving.UNREACHABLE, prober().serves(NOTHING_LISTENING, ""));
    }

    /**
     * A server that accepts the call and never answers: the probe gives up when its own timeout
     * ends, the safety net, and reports the server unreachable. The handler waits on a latch, not a sleep.
     */
    @Test
    void aServerThatNeverAnswersIsUnreachableWhenTheProbeTimesOut() throws Exception {
        var release = new CountDownLatch(1);
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", exchange -> {
            try {
                release.await();
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
            } finally {
                exchange.close();
            }
        });
        server.start();
        String base = "http://127.0.0.1:" + server.getAddress().getPort() + "/v1";
        var probe = new StaticEndpointProber(new ObjectMapper(), HttpClient.newHttpClient(), Duration.ofMillis(300));

        try {
            assertEquals(StaticEndpointProber.Serving.UNREACHABLE, probe.serves(base, MODEL));
        } finally {
            release.countDown();
        }
    }
}
