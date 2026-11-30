package ai.kubemoot.agent.rag;

import ai.kubemoot.agent.config.AgentProperties;
import io.smallrye.config.EnvConfigSource;
import io.smallrye.config.PropertiesConfigSource;
import io.smallrye.config.SmallRyeConfig;
import io.smallrye.config.SmallRyeConfigBuilder;
import org.junit.jupiter.api.Test;

import java.util.Map;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * The operator's indexed settings (KUBEMOOT_RAG_SOURCES_n__THRESHOLD) bind to the optional threshold of each
 * source. Reads the test application.properties plus the sources, with SmallRye alone (no application boot).
 */
class RagSourceThresholdConfigTest {

    private static AgentProperties bind(Map<String, String> sources) {
        boolean env = sources.keySet().stream().anyMatch(key -> key.startsWith("KUBEMOOT_"));
        var source = env ? new EnvConfigSource(sources, 500) : new PropertiesConfigSource(sources, "rag-sources", 500);
        SmallRyeConfig config = new SmallRyeConfigBuilder()
                .addDefaultSources()
                .addDefaultInterceptors()
                .withSources(source)
                .withMapping(AgentProperties.class)
                .build();
        return config.getConfigMapping(AgentProperties.class);
    }

    @Test
    void aSourceBindsItsThresholdAndALaterOneWithoutKeepsNone() {
        var properties = bind(Map.of(
                "kubemoot.rag-sources[0].name", "floored",
                "kubemoot.rag-sources[0].endpoint", "http://floored:8000",
                "kubemoot.rag-sources[0].top-k", "3",
                "kubemoot.rag-sources[0].threshold", "0.35",
                "kubemoot.rag-sources[1].name", "open",
                "kubemoot.rag-sources[1].endpoint", "http://open:8000"));
        var sources = properties.ragSources().orElseThrow();
        assertEquals(2, sources.size());
        assertEquals(Optional.of(0.35), sources.get(0).threshold());
        assertEquals(3, sources.get(0).topK());
        assertTrue(sources.get(1).threshold().isEmpty());
        assertEquals(5, sources.get(1).topK());
    }

    @Test
    void theOperatorsEnvironmentFormBindsToo() {
        var properties = bind(Map.of(
                "KUBEMOOT_RAG_SOURCES_0__NAME", "floored",
                "KUBEMOOT_RAG_SOURCES_0__ENDPOINT", "http://floored:8000",
                "KUBEMOOT_RAG_SOURCES_0__THRESHOLD", "0"));
        assertEquals(Optional.of(0.0), properties.ragSources().orElseThrow().get(0).threshold());
    }
}
