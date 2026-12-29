package kubemoot.ai.mcpgateway.service;

import java.util.Set;

/** Admitted callers for tests that start below the filter that admits them. */
public final class TestCallers {

    public static final String SUBJECT = "system:serviceaccount:crew-a:tester";
    public static final String FOLDER = "crew-a/crew/";

    private TestCallers() {
    }

    /** A caller whose tool list holds every tool, of the crew {@code crew-a/crew}. */
    public static Caller everyTool() {
        return new Caller(SUBJECT, CallerScope.unrestricted(), Set.of(FOLDER), false);
    }
}
