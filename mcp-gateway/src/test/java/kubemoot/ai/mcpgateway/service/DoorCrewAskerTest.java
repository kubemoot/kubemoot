package kubemoot.ai.mcpgateway.service;

import com.sun.net.httpserver.HttpServer;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.List;
import java.util.concurrent.CompletionException;
import java.util.concurrent.CopyOnWriteArrayList;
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
        AtomicInteger opened = new AtomicInteger();
        door.createContext(PATH, exchange -> {
            auth.add(String.valueOf(exchange.getRequestHeaders().getFirst("Authorization")));
            String path = exchange.getRequestURI().getPath();
            String body;
            int status = 200;
            if (path.equals(PATH)) {
                status = postStatus;
                body = "{\"conversationId\":\"c1\",\"requestedAt\":\"2026-12-18T10:00:00Z\"}";
            } else if (path.endsWith("/stream")) {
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
    void aStreamThatEndsWhileTheTurnRunsIsFollowedAgainToTheAnswer() throws Exception {
        DoorCrewAsker asker = asker(200, new String[] {"data: {\"type\":\"phase\"}\n\n", ANSWER + DONE}, "running", Duration.ofSeconds(30));
        assertEquals("found it", asker.ask("q").get());
    }

    @Test
    void theSafetyNetEndsAQuestionThatNeverEnds() throws Exception {
        DoorCrewAsker asker = asker(200, new String[] {"data: {\"type\":\"phase\"}\n\n"}, "running", Duration.ofMillis(300));
        var failure = assertThrows(Exception.class, () -> asker.ask("q").get());
        assertTrue(failure.getCause() instanceof java.util.concurrent.TimeoutException);
    }
}
