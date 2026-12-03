package ai.kubemoot.indexer.config;

import org.junit.jupiter.api.Test;
import org.springframework.core.env.MapPropertySource;
import org.springframework.core.env.StandardEnvironment;
import org.springframework.core.io.support.ResourcePropertySource;

import java.io.IOException;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The datasource is built from the namespace's login: a host, port, database and schema, never a URL. */
class VectorStoreSettingsTest {

    private static StandardEnvironment environment(Map<String, Object> variables) throws IOException {
        StandardEnvironment env = new StandardEnvironment();
        env.getPropertySources().addFirst(new MapPropertySource("variables", variables));
        env.getPropertySources().addLast(new ResourcePropertySource("classpath:application.properties"));
        return env;
    }

    @Test
    void theDatasourceIsTheNamespaceSchemaOnTheInstallationsDatabase() throws IOException {
        StandardEnvironment env = environment(Map.of(
            "KUBEMOOT_VECTORSTORE_HOST", "pg.db.svc",
            "KUBEMOOT_VECTORSTORE_PORT", "5433",
            "KUBEMOOT_VECTORSTORE_DATABASE", "kubemoot",
            "KUBEMOOT_VECTORSTORE_SCHEMA", "kubemoot_team_a",
            "KUBEMOOT_VECTORSTORE_SSLMODE", "require",
            "KUBEMOOT_VECTORSTORE_USER", "kubemoot_team_a",
            "KUBEMOOT_VECTORSTORE_PASSWORD", "pw"));

        assertEquals("jdbc:postgresql://pg.db.svc:5433/kubemoot?currentSchema=kubemoot_team_a,public&sslmode=require",
            env.getProperty("spring.datasource.url"));
        assertEquals("kubemoot_team_a", env.getProperty("spring.datasource.username"));
        assertEquals("kubemoot_team_a", env.getProperty("kubemoot.vectorstore-schema"));
    }

    @Test
    void withoutTheLoginItReadsALocalDatabase() throws IOException {
        StandardEnvironment env = environment(Map.of());

        String url = env.getProperty("spring.datasource.url");
        assertTrue(url != null && url.startsWith("jdbc:postgresql://localhost:5432/vectors"), url);
    }

    @Test
    void noSettingNamesAVectorStoreTypeOrAUrl() throws IOException {
        StandardEnvironment env = environment(Map.of());

        assertEquals(null, env.getProperty("kubemoot.vectorstore-type"));
        assertEquals(null, env.getProperty("kubemoot.vectorstore-endpoint"));
    }
}
