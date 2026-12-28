package ai.kubemoot.agent.chat;

public final class ReadingScope implements AutoCloseable {

    public static boolean active() {
        return CURRENT.get() != null;
    }

    static void note(String toolName, String arguments, boolean failed) {
        ReadingScope scope = CURRENT.get();
        if (scope == null || failed || !WorkspaceTools.readsData(toolName)) {
            return;
        }
        scope.add(MAPPER.readTree(arguments).path("key"));
    }
}
