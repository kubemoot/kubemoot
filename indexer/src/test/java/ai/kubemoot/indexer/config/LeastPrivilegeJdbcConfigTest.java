package ai.kubemoot.indexer.config;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

import java.sql.SQLException;
import javax.sql.DataSource;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.ValueSource;
import org.springframework.jdbc.CannotGetJdbcConnectionException;

/**
 * Which statements the indexer's JdbcTemplate leaves to the operator and which it runs. A statement
 * that is run reaches the data source (here it cannot connect, which is how the test sees it); one
 * that is skipped never asks for a connection.
 */
class LeastPrivilegeJdbcConfigTest {

    private final DataSource dataSource = mock(DataSource.class);

    private LeastPrivilegeJdbcConfig.LeastPrivilegeJdbcTemplate template() throws SQLException {
        when(dataSource.getConnection()).thenThrow(new SQLException("reached the database"));
        return new LeastPrivilegeJdbcConfig.LeastPrivilegeJdbcTemplate(dataSource);
    }

    @ParameterizedTest
    @ValueSource(strings = {
        "CREATE EXTENSION IF NOT EXISTS vector",
        "CREATE EXTENSION IF NOT EXISTS hstore",
        "CREATE EXTENSION IF NOT EXISTS \"uuid-ossp\"",
        "CREATE SCHEMA IF NOT EXISTS kubemoot_team_a",
        "create extension if not exists vector",
        "create schema if not exists kubemoot_team_a",
        "  CREATE   SCHEMA\n\tIF NOT\nEXISTS   kubemoot_team_a  ",
        "CREATE SCHEMA IF NOT EXISTS kubemoot_team_a;",
        "CREATE SCHEMA IF NOT EXISTS \"Quoted Schema\"",
    })
    void whatTheOperatorProvisionedIsSkipped(String sql) throws SQLException {
        template().execute(sql);
        verify(dataSource, never()).getConnection();
    }

    @ParameterizedTest
    @ValueSource(strings = {
        "CREATE TABLE IF NOT EXISTS ns.data_x (id uuid PRIMARY KEY)",
        "CREATE INDEX IF NOT EXISTS spring_ai_vector_index ON ns.data_x USING HNSW (embedding vector_cosine_ops)",
        "CREATE SCHEMA kubemoot_team_a",
        "CREATE EXTENSION vector",
        "DROP SCHEMA IF EXISTS kubemoot_team_a CASCADE",
        "DROP TABLE IF EXISTS ns.data_x",
        "/* a comment */ CREATE SCHEMA IF NOT EXISTS kubemoot_team_a",
        "-- a comment\nCREATE EXTENSION IF NOT EXISTS vector",
        "SELECT 1",
        "SELECT 'CREATE SCHEMA IF NOT EXISTS x'",
        // A second statement must not hide behind the first: the whole string is run, never skipped.
        "CREATE SCHEMA IF NOT EXISTS x; DROP TABLE ns.data_x",
        "CREATE SCHEMA IF NOT EXISTS x;\nCREATE TABLE ns.t (id int)",
        "CREATE EXTENSION IF NOT EXISTS vector; GRANT ALL ON DATABASE vectors TO PUBLIC",
        "CREATE SCHEMA IF NOT EXISTS x AUTHORIZATION postgres",
    })
    void everythingElseIsRun(String sql) throws SQLException {
        LeastPrivilegeJdbcConfig.LeastPrivilegeJdbcTemplate template = template();
        CannotGetJdbcConnectionException thrown = assertThrows(CannotGetJdbcConnectionException.class, () -> template.execute(sql));
        assertEquals("reached the database", thrown.getCause().getMessage());
    }

    @org.junit.jupiter.api.Test
    void aLongNearMissIsRejectedQuickly() {
        String[] hostile = {
            "CREATE" + " ".repeat(200_000) + "x",
            "CREATE EXTENSION IF NOT EXISTS " + "a".repeat(200_000) + " x",
            "CREATE EXTENSION IF NOT EXISTS \"" + "a".repeat(200_000),
            "CREATE EXTENSION IF NOT EXISTS vector" + " ;".repeat(100_000) + "x",
        };
        org.junit.jupiter.api.Assertions.assertTimeoutPreemptively(java.time.Duration.ofSeconds(2), () -> {
            for (String sql : hostile) {
                assertEquals(false, LeastPrivilegeJdbcConfig.OPERATOR_PROVISIONED.matcher(sql).matches());
            }
        });
    }
}
