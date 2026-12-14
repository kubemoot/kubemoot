package kubemoot.ai.mcpgateway.authz;

import java.util.List;

/**
 * A verified caller of the tool port: a ServiceAccount the operator registered as the account of
 * a crew's agents, with the tool lists of the agents that run as it. Two agents of one crew share
 * the crew's account, so the gateway cannot tell them apart and a tool is allowed when any of them
 * may call it.
 *
 * @param namespace      the namespace of the account, which is the namespace of the crew
 * @param serviceAccount the account's name
 * @param crew           the crew the agents belong to, empty for an agent in no crew
 * @param agents         the tool lists of each agent that runs as the account
 */
public record Caller(String namespace, String serviceAccount, String crew, List<ToolLists> agents) {

    public Caller {
        agents = List.copyOf(agents);
    }

    /** The Kubernetes user name of the account, as TokenReview reports it. */
    public String userName() {
        return userName(namespace, serviceAccount);
    }

    public static String userName(String namespace, String serviceAccount) {
        return "system:serviceaccount:" + namespace + ":" + serviceAccount;
    }

    /** One agent's tool lists: an empty enabled list means every tool, and a disabled entry always wins. */
    public record ToolLists(List<String> enabledTools, List<String> disabledTools) {
        public ToolLists {
            enabledTools = List.copyOf(enabledTools);
            disabledTools = List.copyOf(disabledTools);
        }
    }
}
