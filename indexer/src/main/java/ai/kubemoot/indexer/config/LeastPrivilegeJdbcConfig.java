package ai.kubemoot.indexer.config;

import java.util.regex.Pattern;
import javax.sql.DataSource;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.context.annotation.Bean;
import org.springframework.context.annotation.Configuration;
import org.springframework.jdbc.core.JdbcTemplate;

/**
 * The JdbcTemplate the vector store and the indexer share, for a login that owns one schema and
 * nothing else.
 *
 * <p>Spring AI's PgVectorStore, with initialize-schema on, runs {@code CREATE EXTENSION IF NOT
 * EXISTS} for vector, hstore and uuid-ossp and {@code CREATE SCHEMA IF NOT EXISTS <schema>} before it
 * makes the collection's table and index. PostgreSQL checks the privilege to create before it looks
 * at IF NOT EXISTS, so a role without CREATE on the database fails on a schema and extensions that
 * already exist. The operator, the one party that may create them, has made all of these when it
 * provisioned the namespace; this template skips those statements and runs every other one, so the
 * table and index are still Spring AI's own definition and cannot drift from what the store expects.
 */
@Configuration(proxyBeanMethods = false)
public class LeastPrivilegeJdbcConfig {

    private static final Logger LOG = LoggerFactory.getLogger(LeastPrivilegeJdbcConfig.class);

    /** An identifier: a plain name (with dots for a qualified one) or a double-quoted one. */
    private static final String IDENTIFIER = "(?:\"[^\"]++\"|[\\w$.]++)";

    /**
     * The statements the operator's provisioning has already done: one {@code CREATE EXTENSION IF NOT
     * EXISTS <name>} or {@code CREATE SCHEMA IF NOT EXISTS <name>}, nothing before it and nothing after
     * it but a semicolon. The whole string must match, so a second statement cannot ride along with
     * the first; a string that only begins this way is run as it is, and the role's privileges
     * decide what it may do. Every quantifier is possessive, so a long near-miss fails in linear time.
     */
    static final Pattern OPERATOR_PROVISIONED = Pattern.compile(
        "^\\s*+CREATE\\s++(?:EXTENSION|SCHEMA)\\s++IF\\s++NOT\\s++EXISTS\\s++" + IDENTIFIER + "\\s*+;?+\\s*+$",
        Pattern.CASE_INSENSITIVE);

    @Bean
    JdbcTemplate jdbcTemplate(DataSource dataSource) {
        return new LeastPrivilegeJdbcTemplate(dataSource);
    }

    /** A JdbcTemplate that does not run what only the operator may. */
    static final class LeastPrivilegeJdbcTemplate extends JdbcTemplate {

        LeastPrivilegeJdbcTemplate(DataSource dataSource) {
            super(dataSource);
        }

        @Override
        public void execute(String sql) {
            if (OPERATOR_PROVISIONED.matcher(sql).matches()) {
                LOG.debug("Skipping, the operator provisioned it: {}", sql.strip());
                return;
            }
            super.execute(sql);
        }
    }
}
