package kubemoot.ai.mcpgateway.authz;

import java.util.Set;

/**
 * The per-call policy seam: given who calls, which crew, which tool and the names of the
 * arguments (never their values), allow or deny with a reason. The default is the crew's tool
 * lists alone ({@link ToolListPolicy}); a policy engine is a second implementation behind this
 * interface.
 */
public interface ToolCallPolicy {

    Decision decide(Request request);

    /**
     * What a policy sees of one call.
     *
     * @param caller        the verified caller, with its crew
     * @param server        the registered name of the server the call goes to
     * @param tool          the tool, as the server knows it
     * @param argumentNames the names of the arguments, without their values
     */
    record Request(Caller caller, String server, String tool, Set<String> argumentNames) {
        public Request {
            argumentNames = Set.copyOf(argumentNames);
        }
    }

    /** The answer: allowed, or denied with the reason the agent is shown. */
    record Decision(boolean allowed, String reason) {
        public static Decision allow() {
            return new Decision(true, "");
        }

        public static Decision deny(String reason) {
            return new Decision(false, reason);
        }
    }
}
