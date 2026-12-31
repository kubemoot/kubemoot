package ai.kubemoot.agent.prompt;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.networknt.schema.Schema;
import com.networknt.schema.SchemaRegistry;
import com.networknt.schema.SpecificationVersion;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

/**
 * The answer-format schema files the operator ships, against the fields code reads. A JSON Schema
 * validator is used here in a test (it is a test dependency; whether it runs in the native image is
 * not shown), to prove each schema accepts a complete answer and refuses one that lacks a field.
 */
class AnswerFormatsTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String SCHEMA_SUFFIX = ".schema.json";

    @BeforeEach
    void useTheBaseFiles() {
        PromptFiles.useDirectory(null);
    }

    private static JsonNode schemaFile(String name) throws IOException {
        Path dir = Path.of(System.getProperty(PromptFiles.DIRECTORY_PROPERTY));
        return MAPPER.readTree(Files.readString(dir.resolve(name + SCHEMA_SUFFIX)));
    }

    private static List<String> required(JsonNode schema) {
        JsonNode node = schema.has("items") ? schema.get("items").path("required") : schema.path("required");
        List<String> out = new ArrayList<>();
        node.forEach(n -> out.add(n.asText()));
        return out;
    }

    private static boolean valid(String schemaName, String answer) throws IOException {
        Schema schema = SchemaRegistry.withDefaultDialect(SpecificationVersion.DRAFT_2020_12)
                .getSchema(Files.readString(Path.of(System.getProperty(PromptFiles.DIRECTORY_PROPERTY))
                        .resolve(schemaName + SCHEMA_SUFFIX)));
        return schema.validate(answer, com.networknt.schema.InputFormat.JSON).isEmpty();
    }

    @Test
    void theCodesRequiredFieldsAreRequiredByTheSchemas() throws IOException {
        assertEquals(AnswerFormats.ADVISORY, required(schemaFile("advisory")));
        assertEquals(AnswerFormats.SUBCOMMITTEE_SELECTION, required(schemaFile("subcommittee-selection")));
        assertEquals(AnswerFormats.TRIAGE, required(schemaFile("triage")));
        assertEquals(List.of("claim", "refs"), required(schemaFile("claims")));
        assertEquals(AnswerFormats.READING, required(schemaFile("reading")));
        assertEquals(AnswerFormats.TRIAGE_AGENT, required(schemaFile("triage").path("properties").path("agents")));
    }

    @Test
    void completeAnswersValidateAndIncompleteOnesDoNot() throws IOException {
        assertTrue(valid("advisory", "{\"technologies\":[\"k8s\"],\"layers\":[\"app\"],\"wisdom\":\"w\"}"));
        assertFalse(valid("advisory", "{\"technologies\":[\"k8s\"],\"layers\":[\"app\"]}"));
        assertTrue(valid("subcommittee-selection",
                "{\"selected\":[\"a\"],\"brief\":\"b\",\"memberTasks\":{\"a\":\"t\"},\"technologies\":[]}"));
        assertTrue(valid("subcommittee-selection",
                "{\"selected\":[],\"brief\":\"b\",\"memberTasks\":{},\"technologies\":[],\"skills\":[\"s\"],\"extra\":1}"));
        assertTrue(valid("subcommittee-selection",
                "{\"selected\":[],\"answer\":\"a\",\"brief\":\"\",\"memberTasks\":{},\"technologies\":[]}"));
        assertFalse(valid("subcommittee-selection",
                "{\"selected\":[],\"answer\":1,\"brief\":\"\",\"memberTasks\":{},\"technologies\":[]}"));
        assertFalse(valid("subcommittee-selection", "{\"selected\":[\"a\"],\"brief\":\"b\"}"));
        assertTrue(valid("triage", "{\"agents\":[{\"name\":\"a\",\"confidence\":0.9,\"reason\":\"r\"}],\"overallConfidence\":0.8}"));
        assertFalse(valid("triage", "{\"agents\":[{\"confidence\":0.9}]}"));
        assertTrue(valid("claims", "[{\"claim\":\"c\",\"refs\":[\"r\"]}]"));
        assertFalse(valid("claims", "[{\"claim\":\"c\"}]"));
    }

    @Test
    void missingNamesTheFieldsAnAnswerLacks() throws IOException {
        JsonNode answer = MAPPER.readTree("{\"technologies\":[],\"wisdom\":\"w\"}");
        assertEquals(List.of("layers"), AnswerFormats.missing(answer, AnswerFormats.ADVISORY));
        assertEquals(AnswerFormats.TRIAGE, AnswerFormats.missing(null, AnswerFormats.TRIAGE));
        assertEquals(AnswerFormats.TRIAGE, AnswerFormats.missing(MAPPER.readTree("[]"), AnswerFormats.TRIAGE));
        assertTrue(AnswerFormats.missing(MAPPER.readTree("{\"agents\":[]}"), AnswerFormats.TRIAGE).isEmpty());
    }
}
