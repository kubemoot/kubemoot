package ai.kubemoot.agent.nats;

final class DiscussionOrchestrator {

    private void completeDirectAnswer(ThreadState state, String channel, String brief) {
        String answer = publishable(brief, state);
        if (answer.isEmpty()) {
            handleEmptySynthesisResponse(state);
            return;
        }
        completeSynthesisPhase(state, channel, answer, Instant.now(), PHASE_DIRECT);
    }

    private void runSynthesis(ThreadState state, Instant synthesisStart) {
        var result = synthesize(systemPromptFor(state), input, state.threadId);
        String response = publishable(result.text(), state);
        if (response.isEmpty()) {
            handleEmptySynthesisResponse(state);
            return;
        }
        completeSynthesisPhase(state, channel, response, synthesisStart, "synthesized");
    }

    private static String publishable(String text, ThreadState state) {
        String cleaned = ManifestText.answer(text, state.speakers());
        return ProtocolText.isNoAnswer(cleaned) ? "" : cleaned;
    }

    private void handleEmptySynthesisResponse(ThreadState state) {
        closeThread(state, resolveChannel(state), unansweredResponse(state) + notReadNotice(state),
                CoordinatorWire.NO_ANSWER);
    }

    String unansweredResponse(ThreadState state) {
        if (holdsFindings(state)) {
            return buildFallbackResponse(state);
        }
        return namedReason(state).orElseGet(() -> DiscussionFacts.noAnswerText(state.userQuery));
    }

    private void reviseDraft(ThreadState state) {
        var result = chatService.simpleLlmCallWithTokens(systemPromptFor(state), prompt);
        String revised = publishable(result.text(), state);
        state.ratify.revise(revised);
    }

    private String storedResultsForSynthesis(ThreadState state, Instant synthesisStart) {
        if (!DiscussionFacts.noData(discussionMessages(state))) {
            if (DiscussionFacts.onlyWithoutFindings(tableMessages(state))) {
                closeWith(state, synthesisStart, DiscussionFacts.noAnswerText(state.userQuery),
                        CoordinatorWire.NO_ANSWER);
                return null;
            }
            return "";
        }
        return read(state);
    }

    private boolean closeForCapacity(ThreadState state, Instant synthesisStart) {
        return closeWith(state, synthesisStart, capacity, "capacity");
    }

    private Map<String, Object> synthesisMetadata(ThreadState state, String outcome) {
        var metadata = new HashMap<String, Object>(ratificationMetadata(state));
        if (CoordinatorWire.isUnanswered(outcome)) {
            metadata.put(FIELD_OUTCOME, CoordinatorWire.NO_ANSWER);
        }
        return metadata;
    }
}
