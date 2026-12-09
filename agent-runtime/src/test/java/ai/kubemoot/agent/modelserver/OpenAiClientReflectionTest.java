package ai.kubemoot.agent.modelserver;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.PropertyNamingStrategies;
import com.fasterxml.jackson.databind.annotation.JsonNaming;
import io.quarkus.runtime.annotations.RegisterForReflection;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.io.InputStream;
import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.*;

/**
 * The native image can name the OpenAI client's JSON fields: every naming strategy the client's request and
 * response classes declare is registered for reflection, so a library upgrade that adds one fails here, not
 * in a live discussion.
 */
class OpenAiClientReflectionTest {

    /** The reflection configuration langchain4j-open-ai ships for its request and response classes. */
    private static final String CLIENT_REFLECT_CONFIG =
            "META-INF/native-image/dev.langchain4j/langchain4j-open-ai/reflect-config.json";

    @Test
    void everyNamingStrategyTheClientDeclares_isRegisteredForReflection() throws IOException {
        var declared = namingStrategiesOf(clientClasses());
        assertFalse(declared.isEmpty(), "the client's classes declare naming strategies; none found means the "
                + "scan read nothing");
        var registered = Set.of(OpenAiClientReflection.class.getAnnotation(RegisterForReflection.class).targets());
        for (var strategy : declared) {
            assertTrue(registered.contains(strategy), strategy.getName() + " is declared by an OpenAI client class "
                    + "but not registered in OpenAiClientReflection");
        }
    }

    @Test
    void theChatCompletionClasses_useSnakeCase() throws ClassNotFoundException {
        for (var name : List.of("dev.langchain4j.model.openai.internal.chat.ChatCompletionRequest",
                "dev.langchain4j.model.openai.internal.chat.ChatCompletionResponse",
                "dev.langchain4j.model.openai.internal.shared.Usage")) {
            var naming = Class.forName(name).getAnnotation(JsonNaming.class);
            assertNotNull(naming, name + " declares its JSON naming");
            assertEquals(PropertyNamingStrategies.SnakeCaseStrategy.class, naming.value(), name);
        }
    }

    @Test
    void namingStrategiesOf_skipsClassesWithoutAnnotationAndMissingClasses() {
        assertEquals(Set.of(), namingStrategiesOf(List.of(String.class.getName(), "no.such.Class")));
    }

    private static List<String> clientClasses() throws IOException {
        try (InputStream in = Thread.currentThread().getContextClassLoader().getResourceAsStream(CLIENT_REFLECT_CONFIG)) {
            assertNotNull(in, CLIENT_REFLECT_CONFIG + " is on the classpath");
            var names = new ArrayList<String>();
            for (JsonNode entry : new ObjectMapper().readTree(in)) {
                names.add(entry.path("name").asText());
            }
            return names;
        }
    }

    private static Set<Class<?>> namingStrategiesOf(List<String> classNames) {
        var strategies = new LinkedHashSet<Class<?>>();
        for (var name : classNames) {
            try {
                var naming = Class.forName(name, false, OpenAiClientReflectionTest.class.getClassLoader())
                        .getAnnotation(JsonNaming.class);
                if (naming != null) {
                    strategies.add(naming.value());
                }
            } catch (ClassNotFoundException e) {
                // A listed class the jar does not hold names no strategy.
            }
        }
        return strategies;
    }
}
