package ai.kubemoot.indexer.store;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import ai.kubemoot.indexer.config.IndexerConfig;
import ai.kubemoot.indexer.config.LeastPrivilegeJdbcConfig;
import java.util.List;
import java.util.Map;
import org.junit.jupiter.api.Tag;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.condition.EnabledIfEnvironmentVariable;
import org.springframework.ai.document.Document;
import org.springframework.ai.embedding.EmbeddingModel;
import org.springframework.ai.vectorstore.SearchRequest;
import org.springframework.ai.vectorstore.VectorStore;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.autoconfigure.EnableAutoConfiguration;
import org.springframework.boot.context.properties.EnableConfigurationProperties;
import org.springframework.boot.test.context.SpringBootTest;
import org.springframework.boot.test.context.TestConfiguration;
import org.springframework.context.annotation.Bean;
import org.springframework.context.annotation.Import;
import org.springframework.context.annotation.Primary;
import org.springframework.jdbc.core.JdbcTemplate;

/**
 * The indexer's real start-up against a real PostgreSQL with pgvector, as the login the operator
 * provisions for a namespace: the indexer's own application.properties, the PgVectorStore bean
 * Spring AI builds from them, and the JdbcTemplate the indexer ships. The store must initialize
 * (its schema step included), and a document must be written and found.
 *
 * <p>It runs when the database and the login are given in the environment, as the operator's
 * {@code vectorstore-provision} prints them (KUBEMOOT_VECTORSTORE_HOST, _PORT, _DATABASE, _SCHEMA,
 * _SSLMODE, _USER, _PASSWORD) and is skipped otherwise. It needs real infrastructure, so it is a long
 * test ({@code ./gradlew longTest}); the CI vector store job runs it and fails when it did not run
 * (.github/scripts/require-test-ran.sh). Nothing here
 * copies a statement of Spring AI's, so a new statement it issues that the login may not run fails
 * this test.
 */
@SpringBootTest(classes = PgVectorStoreStartupTest.Startup.class, properties = {
    // The embedding client needs a key to be built; the test supplies its own embedding model.
    "spring.ai.openai.api-key=not-used",
    "KUBEMOOT_VECTORSTORE_COLLECTION=startup_test"
})
@Tag("long")
@EnabledIfEnvironmentVariable(named = "KUBEMOOT_VECTORSTORE_USER", matches = ".+")
class PgVectorStoreStartupTest {

    private static final int DIMENSIONS = 768;

    @EnableAutoConfiguration
    @EnableConfigurationProperties(IndexerConfig.class)
    @Import({LeastPrivilegeJdbcConfig.class, Embeddings.class})
    static class Startup {
    }

    @TestConfiguration(proxyBeanMethods = false)
    static class Embeddings {
        @Bean
        @Primary
        EmbeddingModel testEmbeddingModel() {
            return new HashedEmbeddings(DIMENSIONS);
        }
    }

    @Autowired
    VectorStore vectorStore;

    @Autowired
    JdbcTemplate jdbc;

    @Test
    void theStoreInitializesAsTheOperatorsRoleAndAnswersASearch() {
        String schema = System.getenv("KUBEMOOT_VECTORSTORE_SCHEMA");

        // The table is Spring AI's, in the namespace's schema and nowhere else.
        List<String> tables = jdbc.queryForList(
            "SELECT table_schema FROM information_schema.tables WHERE table_name = 'data_startup_test'", String.class);
        assertEquals(List.of(schema), tables, "the collection table must be in the namespace's schema only");
        assertTrue(jdbc.queryForObject(
            "SELECT count(*) FROM pg_indexes WHERE schemaname = ? AND tablename = 'data_startup_test' AND indexdef ILIKE '%hnsw%'",
            Integer.class, schema) > 0, "the HNSW index is missing");

        vectorStore.add(List.of(
            new Document("the moot reaches a decision by deliberation", Map.of("source", "a")),
            new Document("a completely different sentence about gardens", Map.of("source", "b"))));

        List<Document> found = vectorStore.similaritySearch(
            SearchRequest.builder().query("the moot reaches a decision by deliberation").topK(1).build());
        assertEquals(1, found.size());
        assertEquals("a", found.get(0).getMetadata().get("source"));

        // The role is the least privileged one the operator makes: no CREATE on the database.
        assertFalse(jdbc.queryForObject("SELECT has_database_privilege(current_user, current_database(), 'CREATE')", Boolean.class));
        jdbc.execute("DROP TABLE data_startup_test");
    }
}
