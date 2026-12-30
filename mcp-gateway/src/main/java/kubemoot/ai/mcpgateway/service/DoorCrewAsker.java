package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import org.springframework.boot.autoconfigure.condition.ConditionalOnProperty;
import org.springframework.stereotype.Component;

import jakarta.annotation.PreDestroy;

import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.UncheckedIOException;
import java.net.URI;
import java.net.URLEncoder;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.time.Instant;
import java.util.Map;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CompletionException;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.Supplier;

/**
 * Asks a crew through its Moot's door, as any other asker does: POST /api/v1/discussions/{crew}, then the
 * conversation's stream until the crew closes its thread. The gateway asks as its own ServiceAccount. The
 * wait follows the door's state; the safety net only bounds a question that never ends, and when it fires the
 * reading stops, its stream closes and its task is cancelled.
 *
 * <p>The operator's Go client (operator/internal/crewask/door.go) speaks the same protocol and must stay in
 * step with this one: both are tested against operator/internal/crewask/testdata/door-responses.json, so a
 * change to how a door response becomes an answer or a reason changes that file and both suites.
 */
@Component
@ConditionalOnProperty(name = "mcp.gateway.meta-tools.discovery.enabled", havingValue = "true")
public class DoorCrewAsker implements CrewAsker {

    static final String TOKEN_FILE = "/var/run/secrets/kubernetes.io/serviceaccount/token";
    private static final String DISCUSSIONS = "/api/v1/discussions/";
    private static final String AUTHORIZATION = "Authorization";
    private static final String FIELD_TYPE = "type";
    private static final String SAFETY_NET_ENDED = "the safety net ended the wait";
    private static final long RETRY_WAIT_MILLIS = 1000;
    private static final long RETRY_WAIT_MAX_MILLIS = 16000;
    private static final Duration REQUEST_TIMEOUT = Duration.ofSeconds(30);

    private final String doorUrl;
    private final String crew;
    private final Duration safetyNet;
    private final Supplier<String> token;
    private final HttpClient http = HttpClient.newHttpClient();
    private final ObjectMapper mapper = new ObjectMapper();
    private final ExecutorService executor = Executors.newVirtualThreadPerTaskExecutor();

    public DoorCrewAsker(McpGatewayProperties properties) {
        this(properties.getMetaTools().getDiscovery().getDoorUrl(),
            properties.getMetaTools().getDiscovery().getCrew(),
            Duration.ofSeconds(properties.getMetaTools().getDiscovery().getTimeoutSeconds()),
            DoorCrewAsker::serviceAccountToken);
    }

    DoorCrewAsker(String doorUrl, String crew, Duration safetyNet, Supplier<String> token) {
        this.doorUrl = doorUrl == null ? "" : stripTrailingSlashes(doorUrl);
        this.crew = crew;
        this.safetyNet = safetyNet;
        this.token = token;
    }

    /** The address without the slashes that end it; a scan from the end, so no input makes it slow. */
    static String stripTrailingSlashes(String url) {
        int end = url.length();
        while (end > 0 && url.charAt(end - 1) == '/') {
            end--;
        }
        return url.substring(0, end);
    }

    /** Stops the readings still in flight; each closes its stream and ends. */
    @PreDestroy
    public void close() {
        executor.shutdownNow();
    }

    private static String serviceAccountToken() {
        try {
            return Files.readString(Path.of(TOKEN_FILE)).trim();
        } catch (IOException e) {
            throw new UncheckedIOException(e);
        }
    }

    @Override
    public CompletableFuture<String> ask(String question) throws CrewAskException {
        if (doorUrl.isEmpty() || crew == null || crew.isBlank()) {
            throw new CrewAskException(Reason.UNREACHABLE, "no crew door is configured");
        }
        String bearer = bearer();
        String base = doorUrl + DISCUSSIONS + URLEncoder.encode(crew, StandardCharsets.UTF_8);
        JsonNode posted = post(base, question, bearer);
        String conversation = posted.path("conversationId").asText("");
        if (conversation.isEmpty()) {
            throw new CrewAskException(Reason.NO_ANSWER, "the door returned no conversation");
        }
        Reading reading = new Reading(base + "/" + URLEncoder.encode(conversation, StandardCharsets.UTF_8),
            posted.path("requestedAt").asText(""), bearer, Instant.now().plus(safetyNet));
        CompletableFuture<String> answer = new CompletableFuture<>();
        Future<?> task = executor.submit(() -> {
            try {
                answer.complete(reading.follow());
            } catch (CompletionException e) {
                answer.completeExceptionally(e.getCause());
            } catch (RuntimeException e) {
                answer.completeExceptionally(e);
            }
        });
        answer.orTimeout(safetyNet.toMillis(), TimeUnit.MILLISECONDS)
            .whenComplete((result, error) -> {
                reading.cancel();
                task.cancel(true);
            });
        return answer;
    }

    private String bearer() throws CrewAskException {
        try {
            String value = token.get();
            return value == null ? "" : value;
        } catch (UncheckedIOException e) {
            throw new CrewAskException(Reason.TOKEN_UNREADABLE, "the ServiceAccount token could not be read");
        }
    }

    private JsonNode post(String base, String question, String bearer) throws CrewAskException {
        try {
            String body = mapper.writeValueAsString(Map.of("message", question, "incognito", true));
            HttpResponse<String> response = http.send(request(base, bearer)
                .header("Content-Type", "application/json")
                .POST(HttpRequest.BodyPublishers.ofString(body)).build(), HttpResponse.BodyHandlers.ofString());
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

    private static HttpRequest.Builder request(String url, String bearer) {
        HttpRequest.Builder request = HttpRequest.newBuilder(URI.create(url)).timeout(REQUEST_TIMEOUT);
        if (!bearer.isEmpty()) {
            request.header(AUTHORIZATION, "Bearer " + bearer);
        }
        return request;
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

    /** Marks the synthesis of a turn the crew closed without an answer. */
    private static final String OUTCOME_NO_ANSWER = "no_answer";
    private static final String NOT_ANSWERED = "the crew closed the turn as not answered";

    private record StreamReading(String answer, boolean done, String failure, String lastId) { }

    /** One question's reading of its conversation: ends at the deadline or when cancelled. */
    private final class Reading {
        private final String conversationUrl;
        private final String since;
        private final String bearer;
        private final Instant deadline;
        private final AtomicReference<InputStream> open = new AtomicReference<>();
        private volatile boolean cancelled;

        Reading(String conversationUrl, String since, String bearer, Instant deadline) {
            this.conversationUrl = conversationUrl;
            this.since = since;
            this.bearer = bearer;
            this.deadline = deadline;
        }

        /** Stops the reading and closes the stream it holds open. */
        void cancel() {
            cancelled = true;
            InputStream stream = open.getAndSet(null);
            if (stream != null) {
                try {
                    stream.close();
                } catch (IOException ignored) {
                    // closing a stream that already failed has nothing left to report
                }
            }
        }

        private boolean over() {
            return cancelled || Instant.now().isAfter(deadline);
        }

        /** Reads the stream until the thread closes; a stream that ends first is followed again while the turn runs. */
        String follow() {
            String answer;
            try {
                answer = readUntilClosed();
            } catch (CrewAskException e) {
                throw new CompletionException(e);
            } catch (IOException e) {
                throw new CompletionException(over()
                    ? new CrewAskException(Reason.NO_ANSWER, SAFETY_NET_ENDED)
                    : new CrewAskException(Reason.UNREACHABLE, String.valueOf(e.getMessage())));
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                throw new CompletionException(new CrewAskException(Reason.NO_ANSWER, SAFETY_NET_ENDED));
            }
            if (answer.isBlank()) {
                throw new CompletionException(new CrewAskException(Reason.NO_ANSWER, "the thread closed with no answer"));
            }
            return answer;
        }

        private String readUntilClosed() throws IOException, InterruptedException, CrewAskException {
            String answer = "";
            String lastId = "";
            long wait = RETRY_WAIT_MILLIS;
            while (true) {
                StreamReading read = readStream(lastId);
                if (!read.answer().isEmpty()) {
                    answer = read.answer();
                }
                if (!read.lastId().isEmpty()) {
                    lastId = read.lastId();
                }
                if (read.failure() != null) {
                    throw new CrewAskException(Reason.NO_ANSWER, read.failure());
                }
                if (read.done() || !stillWorking()) {
                    return answer;
                }
                if (over()) {
                    throw new CrewAskException(Reason.NO_ANSWER, SAFETY_NET_ENDED);
                }
                Thread.sleep(wait);
                wait = Math.min(wait * 2, RETRY_WAIT_MAX_MILLIS);
            }
        }

        private StreamReading readStream(String lastId) throws IOException, InterruptedException, CrewAskException {
            if (over()) {
                throw new CrewAskException(Reason.NO_ANSWER, SAFETY_NET_ENDED);
            }
            String url = conversationUrl + "/stream?since=" + URLEncoder.encode(since, StandardCharsets.UTF_8)
                + (lastId.isEmpty() ? "" : "&lastEventId=" + URLEncoder.encode(lastId, StandardCharsets.UTF_8));
            HttpResponse<InputStream> response = http.send(request(url, bearer).build(), HttpResponse.BodyHandlers.ofInputStream());
            open.set(response.body());
            try (BufferedReader lines = new BufferedReader(new InputStreamReader(response.body(), StandardCharsets.UTF_8))) {
                checkStatus(response.statusCode());
                return readEvents(lines);
            } finally {
                open.set(null);
            }
        }

        private StreamReading readEvents(BufferedReader lines) throws IOException {
            String answer = "";
            String lastId = "";
            String line;
            while (!over() && (line = lines.readLine()) != null) {
                if (line.startsWith("id:")) {
                    lastId = line.substring("id:".length()).trim();
                } else if (line.startsWith("data:")) {
                    JsonNode event = parse(line.substring("data:".length()).trim());
                    String type = event.path(FIELD_TYPE).asText("");
                    if ("synthesis".equals(type) && OUTCOME_NO_ANSWER.equals(event.path("outcome").asText(""))) {
                        return new StreamReading(answer, false, NOT_ANSWERED, lastId);
                    } else if ("synthesis".equals(type)) {
                        answer = event.path("content").asText("");
                    } else {
                        StreamReading ended = ending(type, event, answer, lastId);
                        if (ended != null) {
                            return ended;
                        }
                    }
                }
            }
            return new StreamReading(answer, false, null, lastId);
        }

        /** The end of the reading when the event closes it, whole or with the crew's error; null when it goes on. */
        private StreamReading ending(String type, JsonNode event, String answer, String lastId) {
            if ("done".equals(type)) {
                return new StreamReading(answer, true, null, lastId);
            }
            if ("error".equals(type)) {
                String error = event.path("error").asText("");
                return new StreamReading(answer, false, error.isEmpty() ? "the crew reported an error" : error, lastId);
            }
            return null;
        }

        private JsonNode parse(String json) {
            try {
                return mapper.readTree(json);
            } catch (IOException e) {
                return mapper.createObjectNode();
            }
        }

        /** True while the conversation has a turn running, queued or paused; an unreadable state counts as finished. */
        private boolean stillWorking() {
            try {
                HttpResponse<String> response = http.send(request(conversationUrl + "/state", bearer).build(), HttpResponse.BodyHandlers.ofString());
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
}
