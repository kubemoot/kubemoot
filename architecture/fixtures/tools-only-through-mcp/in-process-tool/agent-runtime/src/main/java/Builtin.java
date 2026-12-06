package ai.kubemoot.agent.chat;

import dev.langchain4j.agent.tool.Tool;

class Builtin {
    @Tool
    String shell() { return ""; }
}
