package ai.kubemoot.agent.nats;

import java.util.List;

/**
 * What the onboarding and documentation-indexing agents are handed: the facts of one request,
 * under a marker line, and nothing else. What each agent does with them is written in its own
 * PromptModule (the chart ships kubemoot-onboarding and kubemoot-rtfm; a crew
 * that wants other wording references a module of its own). The markers are the vocabulary
 * those modules speak to.
 */
final class OnboardingRequests {

    /** Opens a request that the crew's tools could not answer, with the needs the toolers named. */
    static final String TOOL_GAP = "[TOOL GAP]";

    /** Opens a request that no tooler of the crew could answer. */
    static final String CAPABILITY_GAP = "[CAPABILITY GAP]";

    /** Opens the user's consent to onboard a domain. */
    static final String ONBOARD = "[ONBOARD]";

    /** Opens a request to index the documentation of a newly onboarded server. */
    static final String INDEX_DOCS = "[INDEX DOCS]";

    private OnboardingRequests() {}

    /** A gap where the toolers recognized the question and named what they lack. */
    static String toolGap(String question, String channel, String needs) {
        return new Request(TOOL_GAP)
                .line("Question", question)
                .line("Channel", channel)
                .line("Needs reported", needs)
                .build();
    }

    /** A gap where no tooler could answer the question. */
    static String capabilityGap(String question, String channel) {
        return new Request(CAPABILITY_GAP)
                .line("Question", question)
                .line("Channel", channel)
                .build();
    }

    /**
     * The user's consent to onboard {@code domain}. {@code proposedServer} and {@code registry} are
     * empty when no server was proposed earlier in the discussion.
     */
    static String consent(String domain, String proposedServer, String registry, List<String> docUrls) {
        return new Request(ONBOARD)
                .line("Domain", domain)
                .line("Proposed server", proposedServer)
                .line("Registry", registry)
                .line("Documentation URLs", String.join(", ", docUrls))
                .build();
    }

    /** A newly onboarded server whose documentation is to be indexed. */
    static String indexDocs(String serverName, String domain, String githubUrl, List<String> docUrls) {
        return new Request(INDEX_DOCS)
                .line("Server", serverName)
                .line("Domain", domain)
                .line("GitHub repository", githubUrl)
                .line("Documentation URLs", String.join(", ", docUrls))
                .build();
    }

    /** A marker line followed by one "Name: value" line for each value that is present. */
    private static final class Request {
        private final StringBuilder text;

        Request(String marker) {
            this.text = new StringBuilder(marker);
        }

        Request line(String name, String value) {
            if (value != null && !value.isBlank()) {
                text.append('\n').append(name).append(": ").append(value);
            }
            return this;
        }

        String build() {
            return text.toString();
        }
    }
}
