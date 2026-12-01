package kubemoot.ai.mcpgateway.config;

import com.fasterxml.jackson.annotation.JsonInclude;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.SerializationFeature;
import com.fasterxml.jackson.datatype.jsr310.JavaTimeModule;
import org.springframework.boot.context.properties.EnableConfigurationProperties;
import org.springframework.context.annotation.Bean;
import org.springframework.context.annotation.Configuration;
import org.springframework.http.client.reactive.ReactorClientHttpConnector;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.netty.http.client.HttpClient;
import reactor.netty.resources.ConnectionProvider;

@Configuration
@EnableConfigurationProperties(McpGatewayProperties.class)
public class McpConfig {

    private final McpGatewayProperties properties;

    public McpConfig(McpGatewayProperties properties) {
        this.properties = properties;
    }

    @Bean
    public ObjectMapper objectMapper() {
        ObjectMapper mapper = new ObjectMapper();
        mapper.setSerializationInclusion(JsonInclude.Include.NON_NULL);
        mapper.disable(SerializationFeature.WRITE_DATES_AS_TIMESTAMPS);
        mapper.registerModule(new JavaTimeModule());
        return mapper;
    }

    /** The pool every MCP server connection is drawn from, with the idle and life limits of the properties. */
    @Bean(destroyMethod = "dispose")
    public ConnectionProvider mcpConnectionProvider() {
        var connections = properties.getConnections();
        connections.validate();
        properties.getPersonTools().validate();
        return ConnectionProvider.builder("mcp-gateway")
            .maxIdleTime(connections.getMaxIdleTime())
            .maxLifeTime(connections.getMaxLifeTime())
            .evictInBackground(connections.getEvictInterval())
            .build();
    }

    @Bean
    public WebClient.Builder webClientBuilder(ConnectionProvider mcpConnectionProvider) {
        int maxResponseBytes = properties.maxResponseBytes();
        return WebClient.builder()
            .codecs(codecs -> codecs.defaultCodecs().maxInMemorySize(maxResponseBytes))
            .clientConnector(new ReactorClientHttpConnector(httpClient(mcpConnectionProvider)));
    }

    /**
     * The HTTP client of every upstream call. Redirects are never followed: a call carries a
     * person's token, which must go only to the address it was sent to and never to wherever a
     * server points.
     */
    public static HttpClient httpClient(ConnectionProvider provider) {
        return HttpClient.create(provider).followRedirect(false);
    }
}
