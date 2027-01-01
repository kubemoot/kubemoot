package kubemoot.ai.mcpgateway.controller;

import kubemoot.ai.mcpgateway.service.CallerScopes;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RestController;

import java.util.Map;

/**
 * Says which callers list the gateway holds, so the operator reports the gateway Ready only once the
 * list it wrote has reached it. An admin route: served on the admin port, with the admin token. It
 * answers the list's digest and never the list.
 */
@RestController
@RequestMapping("/admin/callers")
public class CallersController {

    private final CallerScopes callers;

    public CallersController(CallerScopes callers) {
        this.callers = callers;
    }

    @GetMapping("/revision")
    public Map<String, String> revision() {
        return Map.of("revision", callers.heldRevision());
    }
}
