package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import org.springframework.boot.autoconfigure.condition.ConditionalOnProperty;
import org.springframework.stereotype.Component;

import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStreamReader;
import java.net.URI;
import java.net.URLEncoder;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.util.Map;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.Executors;
import java.util.function.Supplier;

/**
 * Asks a crew through its Moot's door, as any other asker does: POST /api/v1/discussions/{crew}, then the
 * conversation's stream until the crew closes its thread. The gateway asks as its own ServiceAccount. The
 * wait follows the door's state; the safety net only bounds a question that never ends.
 */
@Component
@ConditionalOnProperty(name = "mcp.gateway.meta-tools.discovery.enabled", havingValue = "true")
public class DoorCrewAsker implements CrewAsker {

    static final String TOKEN_FILE = "/var/run/secrets/kubernetes.io/serviceaccount/token";
    private static final String DISCUSSIONS = "/api/v1/discussions/";
    private static final String AUTHORIZATION = "Authorization";
    private static final String FIELD_TYPE = "type";
    private static final long RETRY_WAIT_MILLIS = 1000;

    private final String doorUrl;
    private final String crew;
    private final Duration safetyNet;
    private final Supplier<String> token;
    private final HttpClient http = HttpClient.newHttpClient();
    private final ObjectMapper mapper = new ObjectMapper();

    public DoorCrewAsker(McpGatewayProperties properties) {
        this(properties.getMetaTools().getDiscovery().getDoorUrl(),
            properties.getMetaTools().getDiscovery().getCrew(),
            Duration.ofSeconds(properties.getMetaTools().getDiscovery().getTimeoutSeconds()),
            DoorCrewAsker::serviceAccountToken);
    }

    DoorCrewAsker(String doorUrl, String crew, Duration safetyNet, Supplier<String> token) {
        this.doorUrl = doorUrl == null ? "" : doorUrl.replaceAll("/+$", "");
        this.crew = crew;
        this.safetyNet = safetyNet;
        this.token = token;
    }

    private static String serviceAccountToken() {
        try {
            return Files.readString(Path.of(TOKEN_FILE)).trim();
        } catch (IOException e) {
            return "";
        }
    }

    @Override
    public CompletableFuture<String> ask(String question) throws CrewAskException {
        if (doorUrl.isEmpty() || crew == null || crew.isBlank()) {
            throw new CrewAskException(Reason.UNREACHABLE, "no crew door is configured");
        }
        String base = doorUrl + DISCUSSIONS + URLEncoder.encode(crew, StandardCharsets.UTF_8);
        JsonNode posted = post(base, question);
        String conversation = posted.path("conversationId").asText("");
        if (conversation.isEmpty()) {
            throw new CrewAskException(Reason.NO_ANSWER, "the door returned no conversation");
        }
        String since = posted.path("requestedAt").asText("");
        String conversationUrl = base + "/" + URLEncoder.encode(conversation, StandardCharsets.UTF_8);
        CompletableFuture<String> answer = CompletableFuture.supplyAsync(() -> follow(conversationUrl, since),
            Executors.newVirtualThreadPerTaskExecutor());
        return answer.orTimeout(safetyNet.toMillis(), java.util.concurrent.TimeUnit.MILLISECONDS);
    }

    private JsonNode post(String base, String question) throws CrewAskException {
        try {
            String body = mapper.writeValueAsString(Map.of("message", question, "incognito", true));
            HttpResponse<String> response = send(HttpRequest.newBuilder(URI.create(base))
                .header("Content-Type", "application/json")
                .POST(HttpRequest.BodyPublishers.ofString(body)), HttpResponse.BodyHandlers.ofString());
            checkStatus(response.statusCode());
            return mapper.readTree(response.body());
        } catch (IOException e) {
            throw new CrewAskException(Reason.UNREACHABLE, String.valueOf(e.getMessage()));
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new CrewAskException(Reason.NO_ANSWER, "interrupted");
        } catch (IllegalArgumentException e) {
            throw new CrewAskException(Reason.UNREACHABLE, "the door address is not valid");
        }
    }

    private <T> HttpResponse<T> send(HttpRequest.Builder request, HttpResponse.BodyHandler<T> handler)
            throws IOException, InterruptedException {
        String bearer = token.get();
        if (bearer != null && !bearer.isEmpty()) {
            request.header(AUTHORIZATION, "Bearer " + bearer);
        }
        return http.send(request.build(), handler);
    }

    private static void checkStatus(int code) throws CrewAskException {
        if (code == 401 || code == 403) {
            throw new CrewAskException(Reason.REFUSED, "the door answered " + code);
        }
        if (code == 404 || code == 429 || code >= 500) {
            throw new CrewAskException(Reason.UNREACHABLE, "the door answered " + code);
        }
        if (code >= 300) {
            throw new CrewAskException(Reason.NO_ANSWER, "the door answered " + code);
        }
    }

    /** Reads the stream until the thread closes; a stream that ends first is followed again while the turn runs. */
    private String follow(String conversationUrl, String since) {
        String answer = "";
        try {
            while (true) {
                StreamReading read = readStream(conversationUrl, since);
                if (!read.answer().isEmpty()) {
                    answer = read.answer();
                }
                if (read.failure() != null) {
                    throw new CrewAskException(Reason.NO_ANSWER, read.failure());
                }
                if (read.done() || !stillWorking(conversationUrl)) {
                    break;
                }
                Thread.sleep(RETRY_WAIT_MILLIS);
            }
        } catch (CrewAskException e) {
            throw new java.util.concurrent.CompletionException(e);
        } catch (IOException e) {
            throw new java.util.concurrent.CompletionException(new CrewAskException(Reason.UNREACHABLE, String.valueOf(e.getMessage())));
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new java.util.concurrent.CompletionException(new CrewAskException(Reason.NO_ANSWER, "interrupted"));
        }
        if (answer.isBlank()) {
            throw new java.util.concurrent.CompletionException(new CrewAskException(Reason.NO_ANSWER, "the thread closed with no answer"));
        }
        return answer;
    }

    private record StreamReading(String answer, boolean done, String failure) { }

    private StreamReading readStream(String conversationUrl, String since) throws IOException, InterruptedException, CrewAskException {
        String url = conversationUrl + "/stream?since=" + URLEncoder.encode(since, StandardCharsets.UTF_8);
        HttpResponse<java.io.InputStream> response = send(HttpRequest.newBuilder(URI.create(url)), HttpResponse.BodyHandlers.ofInputStream());
        checkStatus(response.statusCode());
        String answer = "";
        try (BufferedReader lines = new BufferedReader(new InputStreamReader(response.body(), StandardCharsets.UTF_8))) {
            String line;
            while ((line = lines.readLine()) != null) {
                if (!line.startsWith("data:")) {
                    continue;
                }
                JsonNode event = parse(line.substring("data:".length()).trim());
                String type = event.path(FIELD_TYPE).asText("");
                if ("synthesis".equals(type)) {
                    answer = event.path("content").asText("");
                } else if ("done".equals(type)) {
                    return new StreamReading(answer, true, null);
                } else if ("error".equals(type)) {
                    String error = event.path("error").asText("");
                    return new StreamReading(answer, false, error.isEmpty() ? "the crew reported an error" : error);
                }
            }
        }
        return new StreamReading(answer, false, null);
    }

    private JsonNode parse(String json) {
        try {
            return mapper.readTree(json);
        } catch (IOException e) {
            return mapper.createObjectNode();
        }
    }

    /** True while the conversation has a turn running, queued or paused; an unreadable state counts as finished. */
    private boolean stillWorking(String conversationUrl) {
        try {
            HttpResponse<String> response = send(HttpRequest.newBuilder(URI.create(conversationUrl + "/state")), HttpResponse.BodyHandlers.ofString());
            if (response.statusCode() >= 300) {
                return false;
            }
            String state = mapper.readTree(response.body()).path("state").asText("");
            return "running".equals(state) || "queued".equals(state) || "paused".equals(state);
        } catch (IOException e) {
            return false;
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            return false;
        }
    }
}
