package ai.kubemoot.agent.chat;

import dev.langchain4j.agent.tool.ToolExecutionRequest;
import dev.langchain4j.agent.tool.ToolSpecification;

import java.util.List;
import java.util.Optional;

/** One built-in tool offered on a coordinator call (see {@link ChatService#simpleLlmCallOffering}). */
public interface OfferedTool {

    /** The tool as the model sees it. */
    ToolSpecification spec();

    /** Takes the model's calls: empty when taken, else what the model is told before it replies. */
    Optional<String> take(List<ToolExecutionRequest> calls);
}
