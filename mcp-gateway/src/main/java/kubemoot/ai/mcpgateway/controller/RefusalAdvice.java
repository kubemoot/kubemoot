package kubemoot.ai.mcpgateway.controller;

import kubemoot.ai.mcpgateway.authz.Refusal;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.ExceptionHandler;
import org.springframework.web.bind.annotation.RestControllerAdvice;

import java.util.Map;

/** Answers a refused call with its status and the sentence that says why. */
@RestControllerAdvice
public class RefusalAdvice {

    private static final Logger log = LoggerFactory.getLogger(RefusalAdvice.class);

    @ExceptionHandler(Refusal.class)
    public ResponseEntity<Map<String, String>> refused(Refusal refusal) {
        log.warn("Tool call refused ({}): {}", refusal.status(), refusal.getMessage());
        return ResponseEntity.status(refusal.status()).body(Map.of("error", refusal.getMessage()));
    }
}
