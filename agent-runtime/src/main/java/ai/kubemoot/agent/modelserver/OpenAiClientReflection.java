package ai.kubemoot.agent.modelserver;

import com.fasterxml.jackson.databind.PropertyNamingStrategies;
import io.quarkus.runtime.annotations.RegisterForReflection;

/**
 * What the native image needs to write and read the OpenAI-compatible API through the langchain4j OpenAI
 * client that {@link ChatModelPool} builds every chat model on.
 *
 * <p>The client's request and response classes ship their own native-image reflection configuration, but
 * they name their JSON fields with {@code @JsonNaming(SnakeCaseStrategy.class)}, and Jackson creates that
 * strategy by reflection: without its constructor registered, every chat completion fails before it is sent.
 * No Quarkus extension registers it for the plain library. {@code OpenAiClientReflectionTest} fails when a
 * client class names a strategy that is not listed here, and the native check
 * ({@code .github/scripts/run-native-check.sh}) makes one real chat completion with the native binary.
 */
@RegisterForReflection(targets = PropertyNamingStrategies.SnakeCaseStrategy.class)
public final class OpenAiClientReflection {

    private OpenAiClientReflection() {
    }
}
