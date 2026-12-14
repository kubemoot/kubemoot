package kubemoot.ai.mcpgateway.controller;

import com.fasterxml.jackson.databind.JsonNode;
import kubemoot.ai.mcpgateway.authz.CallerRegistry;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.http.HttpStatus;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.PutMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RestController;

import java.util.Map;

/**
 * Where the operator sends the callers this gateway serves: {@code PUT /admin/callers}, a whole
 * registry that replaces the last. It is an admin route, so it is served on the admin port to the
 * holder of the admin token only; the tool port answers it 404.
 */
@RestController
@RequestMapping("/admin/callers")
public class CallerRegistryController {

    private static final Logger log = LoggerFactory.getLogger(CallerRegistryController.class);

    private final CallerRegistry registry;

    public CallerRegistryController(CallerRegistry registry) {
        this.registry = registry;
    }

    @PutMapping
    public ResponseEntity<Map<String, Object>> replace(@RequestBody JsonNode body) {
        try {
            registry.replace(body);
        } catch (IllegalArgumentException e) {
            return ResponseEntity.status(HttpStatus.BAD_REQUEST).body(Map.of("error", e.getMessage()));
        }
        log.info("Caller registry replaced: {} callers", registry.size());
        return ResponseEntity.ok(Map.of("callers", registry.size()));
    }
}
