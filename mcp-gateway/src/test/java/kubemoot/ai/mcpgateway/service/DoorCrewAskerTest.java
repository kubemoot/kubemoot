package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import org.awaitility.Awaitility;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.io.UncheckedIOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.nio.file.Path;
import java.time.Duration;
import java.util.List;
import java.util.concurrent.CompletionException;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.TimeoutException;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The door client against a fake door: answer, refused, unreachable, no answer, and a slow answer followed by state. */
class DoorCrewAskerTest {

    private static final String PATH = "/api/v1/discussions/scout";
    private static final String DONE = "data: {\"type\":\"done\"}\n\n";
    private static final String ANSWER = "data: {\"type\":\"synthesis\",\"content\":\"found it\"}\n\n";

    private HttpServer door;
    private final List<String> auth = new CopyOnWriteArrayList<>();
    private final List<String> streamQueries = new CopyOnWriteArrayList<>();
    private final AtomicInteger opened = new AtomicInteger();

    @AfterEach
    void stop() {
        if (door != null) {
            door.stop(0);
        }
    }

    private DoorCrewAsker asker(int postStatus, String stream, String state) throws IOException {
        return asker(postStatus, new String[] {stream}, state, Duration.ofSeconds(30));
    }

    private DoorCrewAsker asker(int postStatus, String[] streams, String state, Duration net) throws IOException {
        door = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        door.createContext(PATH, exchange -> {
            auth.add(String.valueOf(exchange.getRequestHeaders().getFirst("Authorization")));
            String path = exchange.getRequestURI().getPath();
            String body;
            int status = 200;
            if (path.equals(PATH)) {
                status = postStatus;
                body = "{\"conversationId\":\"c1\",\"requestedAt\":\"2026-12-18T10:00:00Z\"}";
            } else if (path.endsWith("/stream")) {
                streamQueries.add(String.valueOf(exchange.getRequestURI().getQuery()));
                body = streams[Math.min(opened.getAndIncrement(), streams.length - 1)];
            } else {
                body = "{\"state\":\"" + state + "\"}";
            }
            byte[] bytes = body.getBytes(StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(status, status == 200 ? bytes.length : -1);
            if (status == 200) {
                exchange.getResponseBody().write(bytes);
            }
            exchange.close();
        });
        door.start();
        return new DoorCrewAsker("http://127.0.0.1:" + door.getAddress().getPort(), "scout", net, () -> "gw-token");
    }

    private static CrewAsker.Reason reasonOf(Throwable t) {
        Throwable cause = t instanceof CompletionException || t.getCause() != null ? t.getCause() : t;
        return ((CrewAsker.CrewAskException) cause).reason();
    }

    @Test
    void returnsTheCrewsAnswerAsTheGatewaysServiceAccount() throws Exception {
        assertEquals("found it", asker(200, ANSWER + DONE, "finished").ask("q").get());
        assertTrue(auth.stream().allMatch("Bearer gw-token"::equals));
    }

    @Test
    void aTurnClosedAsNotAnsweredIsNoAnswer() throws Exception {
        String notAnswered = "data: {\"type\":\"synthesis\",\"content\":\"none\",\"outcome\":\"no_answer\"}\n\n";
        var future = asker(200, notAnswered + DONE, "finished").ask("q");

        var failure = assertThrows(Exception.class, future::get);

        assertEquals(CrewAsker.Reason.NO_ANSWER, reasonOf(failure.getCause()));
        assertTrue(failure.getCause().getMessage().contains("not answered"), failure.getCause().getMessage());
    }

    @Test
    void aRefusalAtTheDoorIsRefused() throws Exception {
        for (int status : new int[] {401, 403}) {
            DoorCrewAsker asker = asker(status, DONE, "finished");
            assertEquals(CrewAsker.Reason.REFUSED, assertThrows(CrewAsker.CrewAskException.class, () -> asker.ask("q")).reason());
            stop();
        }
    }

    @Test
    void anUnknownCrewOrADownDoorIsUnreachable() throws Exception {
        for (int status : new int[] {404, 503}) {
            DoorCrewAsker asker = asker(status, DONE, "finished");
            assertEquals(CrewAsker.Reason.UNREACHABLE, assertThrows(CrewAsker.CrewAskException.class, () -> asker.ask("q")).reason());
            stop();
        }
    }

    @Test
    void nothingListeningIsUnreachable() {
        DoorCrewAsker asker = new DoorCrewAsker("http://127.0.0.1:1", "scout", Duration.ofSeconds(5), () -> "");
        assertEquals(CrewAsker.Reason.UNREACHABLE, assertThrows(CrewAsker.CrewAskException.class, () -> asker.ask("q")).reason());
    }

    @Test
    void noDoorConfiguredIsUnreachable() {
        DoorCrewAsker asker = new DoorCrewAsker("", "scout", Duration.ofSeconds(5), () -> "");
        assertEquals(CrewAsker.Reason.UNREACHABLE, assertThrows(CrewAsker.CrewAskException.class, () -> asker.ask("q")).reason());
    }

    @Test
    void aThreadClosedWithoutAnAnswerOrAnErrorEventIsNoAnswer() throws Exception {
        for (String stream : List.of(DONE, "data: {\"type\":\"error\",\"error\":\"no model\"}\n\n")) {
            DoorCrewAsker asker = asker(200, stream, "finished");
            var future = asker.ask("q");
            var failure = assertThrows(Exception.class, future::get);
            assertEquals(CrewAsker.Reason.NO_ANSWER, reasonOf(failure.getCause()));
            stop();
        }
    }

    @Test
    void trailingSlashesAreStrippedFromTheDoorAddressWhateverItsLength() {
        assertEquals("http://door", DoorCrewAsker.stripTrailingSlashes("http://door"));
        assertEquals("http://door", DoorCrewAsker.stripTrailingSlashes("http://door/"));
        assertEquals("http://door/a", DoorCrewAsker.stripTrailingSlashes("http://door/a///"));
        assertEquals("", DoorCrewAsker.stripTrailingSlashes("////"));
        assertEquals("", DoorCrewAsker.stripTrailingSlashes(""));
        String adversarial = "/".repeat(200_000) + "x" + "/".repeat(200_000);
        assertEquals("/".repeat(200_000) + "x",
            org.junit.jupiter.api.Assertions.assertTimeoutPreemptively(Duration.ofSeconds(30),
                () -> DoorCrewAsker.stripTrailingSlashes(adversarial)));
    }

    @Test
    void aStreamThatEndsWhileTheTurnRunsIsFollowedAgainToTheAnswer() throws Exception {
        DoorCrewAsker asker = asker(200, new String[] {"data: {\"type\":\"phase\"}\n\n", ANSWER + DONE}, "running", Duration.ofSeconds(30));
        assertEquals("found it", asker.ask("q").get());
    }

    @Test
    void theSafetyNetEndsAQuestionThatNeverEnds() throws Exception {
        DoorCrewAsker asker = asker(200, new String[] {"data: {\"type\":\"phase\"}\n\n"}, "running", Duration.ofMillis(300));
        var failure = assertThrows(Exception.class, () -> asker.ask("q").get());
        assertTrue(failure.getCause() instanceof TimeoutException);
    }

    @Test
    void aQuestionTheSafetyNetEndedStopsPolling() throws Exception {
        DoorCrewAsker asker = asker(200, new String[] {"data: {\"type\":\"phase\"}\n\n"}, "running", Duration.ofMillis(300));
        assertThrows(Exception.class, () -> asker.ask("q").get());
        AtomicInteger sampled = new AtomicInteger(-1);
        Awaitility.await().pollInterval(Duration.ofMillis(200)).atMost(Duration.ofSeconds(10))
                .until(() -> opened.get() == sampled.getAndSet(opened.get()));
        int settled = opened.get();
        Awaitility.await().during(Duration.ofMillis(2500)).atMost(Duration.ofSeconds(10))
                .until(() -> opened.get() == settled);
        asker.close();
    }

    @Test
    void aStreamThatEndsWhileTheTurnRunsResumesAfterTheLastEventId() throws Exception {
        DoorCrewAsker asker = asker(200, new String[] {"id: t:1\ndata: {\"type\":\"phase\"}\n\n", "id: t:2\n" + ANSWER + DONE}, "running", Duration.ofSeconds(30));
        assertEquals("found it", asker.ask("q").get());
        assertTrue(streamQueries.get(0).startsWith("since="), streamQueries.toString());
        assertTrue(streamQueries.get(1).contains("lastEventId=t:1"), streamQueries.toString());
    }

    @Test
    void anUnreadableTokenIsItsOwnReasonAndAsksNothing() throws Exception {
        DoorCrewAsker asker = asker(200, ANSWER + DONE, "finished");
        DoorCrewAsker unreadable = new DoorCrewAsker("http://127.0.0.1:" + door.getAddress().getPort(), "scout", Duration.ofSeconds(5),
            () -> { throw new UncheckedIOException(new IOException("no token file")); });
        assertEquals(CrewAsker.Reason.TOKEN_UNREADABLE, assertThrows(CrewAsker.CrewAskException.class, () -> unreadable.ask("q")).reason());
        assertTrue(auth.isEmpty(), "the door saw a call although the token could not be read");
        asker.close();
    }

    /** The door responses the operator's Go client is tested against too: the two clients stay in step. */
    @Test
    void followsTheSharedDoorResponses() throws Exception {
        JsonNode fixture = new ObjectMapper().readTree(Path.of("../operator/internal/crewask/testdata/door-responses.json").toFile());
        assertTrue(fixture.path("cases").size() > 0);
        for (JsonNode c : fixture.path("cases")) {
            door = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
            AtomicInteger streamsOpened = new AtomicInteger();
            door.createContext(PATH, exchange -> serve(exchange, c, streamsOpened));
            door.start();
            DoorCrewAsker asker = new DoorCrewAsker("http://127.0.0.1:" + door.getAddress().getPort(), "scout", Duration.ofSeconds(30), () -> "gw-token");
            String reason;
            String answer = "";
            try {
                answer = asker.ask("q").get();
                reason = "Answered";
            } catch (CrewAsker.CrewAskException e) {
                reason = e.reason().label();
            } catch (Exception e) {
                reason = reasonOf(e.getCause()).label();
            }
            assertEquals(c.path("want").path("reason").asText(), reason, c.path("name").asText());
            assertEquals(c.path("want").path("answer").asText(), answer, c.path("name").asText());
            asker.close();
            stop();
        }
    }

    private static void serve(HttpExchange exchange, JsonNode c, AtomicInteger streamsOpened) throws IOException {
        String path = exchange.getRequestURI().getPath();
        int status = 200;
        String body;
        if (path.equals(PATH)) {
            status = c.path("post").path("status").asInt();
            body = c.path("post").path("body").toString();
        } else if (path.endsWith("/stream")) {
            JsonNode streams = c.path("streams");
            JsonNode s = streams.get(Math.min(streamsOpened.getAndIncrement(), streams.size() - 1));
            status = s.path("status").asInt();
            StringBuilder events = new StringBuilder();
            int n = 0;
            for (JsonNode e : s.path("events")) {
                events.append("id: t:").append(++n).append("\ndata: ").append(e.asText()).append("\n\n");
            }
            body = events.toString();
        } else {
            body = "{\"state\":\"" + c.path("state").asText() + "\"}";
        }
        byte[] bytes = body.getBytes(StandardCharsets.UTF_8);
        boolean hasBody = status < 300;
        exchange.sendResponseHeaders(status, hasBody ? bytes.length : -1);
        if (hasBody) {
            exchange.getResponseBody().write(bytes);
        }
        exchange.close();
    }
}
