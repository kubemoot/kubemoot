package ai.kubemoot.agent.nats;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;

import java.util.List;
import org.junit.jupiter.api.Test;

/** A request is a marker and the facts; what to do with them is the agent's PromptModule, not this text. */
class OnboardingRequestsTest {

    @Test
    void aToolGapCarriesTheQuestionTheChannelAndTheNeeds() {
        assertEquals("[TOOL GAP]\nQuestion: is kafka lagging?\nChannel: general\nNeeds reported: a kafka tool",
                OnboardingRequests.toolGap("is kafka lagging?", "general", "a kafka tool"));
    }

    @Test
    void aCapabilityGapCarriesTheQuestionAndTheChannel() {
        assertEquals("[CAPABILITY GAP]\nQuestion: q\nChannel: c", OnboardingRequests.capabilityGap("q", "c"));
    }

    @Test
    void aConsentLeavesOutWhatWasNotProposed() {
        assertEquals("[ONBOARD]\nDomain: kafka", OnboardingRequests.consent("kafka", "", "", List.of()));
        assertEquals("[ONBOARD]\nDomain: kafka\nProposed server: kafka-mcp\nRegistry: https://r.example\n"
                        + "Documentation URLs: https://a.example, https://b.example",
                OnboardingRequests.consent("kafka", "kafka-mcp", "https://r.example",
                        List.of("https://a.example", "https://b.example")));
    }

    @Test
    void aNullOrBlankFactIsLeftOut() {
        assertEquals("[CAPABILITY GAP]\nQuestion: q", OnboardingRequests.capabilityGap("q", null));
        assertEquals("[CAPABILITY GAP]", OnboardingRequests.capabilityGap("  ", ""));
    }

    @Test
    void indexingNamesTheServerTheDomainTheRepositoryAndTheLinks() {
        assertEquals("[INDEX DOCS]\nServer: kafka-mcp\nDomain: kafka",
                OnboardingRequests.indexDocs("kafka-mcp", "kafka", "", List.of()));
        String full = OnboardingRequests.indexDocs("s", "d", "https://github.com/o/r", List.of("https://x.example"));
        assertEquals("[INDEX DOCS]\nServer: s\nDomain: d\nGitHub repository: https://github.com/o/r\n"
                + "Documentation URLs: https://x.example", full);
    }

    @Test
    void noRequestCarriesAnInstruction() {
        String all = OnboardingRequests.toolGap("q", "c", "n") + OnboardingRequests.consent("d", "s", "r", List.of("u"))
                + OnboardingRequests.indexDocs("s", "d", "g", List.of("u"));
        for (String instruction : List.of("Create", "Search", "namespace", "labels", "transport")) {
            assertFalse(all.contains(instruction), instruction + " belongs in the agent's PromptModule");
        }
    }
}
