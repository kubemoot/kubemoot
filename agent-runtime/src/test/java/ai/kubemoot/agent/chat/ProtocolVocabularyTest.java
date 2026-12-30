package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.signal.SignalEffect;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;
import java.util.TreeSet;
import java.util.regex.Pattern;
import java.util.stream.Stream;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;

/** The vocabulary stays what the bus contract and the runtime's own writers define. */
class ProtocolVocabularyTest {

    private static final Path SCHEMA = Path.of("..", "operator", "pkg", "bus", "schema");
    private static final Path SOURCES = Path.of("src", "main", "java");

    /** A bracket tag opening a string literal: the form the runtime writes. */
    private static final Pattern WRITTEN_TAG =
            Pattern.compile("\"\\[([A-Z][A-Z_-]++(?: [A-Z][A-Z_-]*+)*+)(?=[] :=,\"])");

    private static Set<String> enumAt(String file, String... path) throws IOException {
        JsonNode node = new ObjectMapper().readTree(SCHEMA.resolve(file).toFile());
        for (String field : path) {
            node = node.path(field);
        }
        var values = new HashSet<String>();
        node.path("enum").forEach(v -> values.add(v.asText()));
        return values;
    }

    private static Set<String> logField(String field) throws IOException {
        return enumAt("coordinator-event.json", "definitions", "CoordinatorEventFields", "properties", field);
    }

    @Test
    void theLogKindsAreThoseOfTheBusContract() throws IOException {
        assertEquals(enumAt("coordinator-event.json", "properties", "type"), ProtocolVocabulary.LOG_KINDS);
    }

    @Test
    void theStepNamesAreTheMessageKindsSignalsAndPhases() throws IOException {
        var expected = new TreeSet<String>(enumAt("discussion-message.json", "properties", "messageType"));
        expected.addAll(logField("signal"));
        Stream.concat(logField("phase").stream(), Stream.of(SignalEffect.values()).map(Enum::name))
                .filter(name -> !"DECLARED".equals(name))
                .forEach(name -> expected.add(name.toLowerCase(Locale.ROOT)));
        // the phase EVALUATING and the signal evaluating are one name
        assertEquals(expected, new TreeSet<>(ProtocolVocabulary.STEP_NAMES));
    }

    @Test
    void everyTagTheRuntimeWritesIsInTheVocabulary() throws IOException {
        var unknown = new TreeSet<String>();
        List<Path> files;
        try (var walk = Files.walk(SOURCES)) {
            files = walk.filter(f -> f.toString().endsWith(".java")).toList();
        }
        for (Path file : files) {
            var found = WRITTEN_TAG.matcher(Files.readString(file));
            while (found.find()) {
                if (!ProtocolVocabulary.names(found.group(1))) {
                    unknown.add(found.group(1));
                }
            }
        }
        assertEquals(Set.of(), unknown);
    }
}
