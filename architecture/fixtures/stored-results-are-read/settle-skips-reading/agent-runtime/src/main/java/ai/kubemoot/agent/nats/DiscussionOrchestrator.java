package ai.kubemoot.agent.nats;

public class DiscussionOrchestrator {

    private final ReadingRound reading = new ReadingRound(this);

    void settlePhase(ThreadState state, Instant now, long elapsed, PhaseSettle cfg) {
        checkEvaluationTimeouts(state);
        if (heldOrAdvancedAfterReadings(state, cfg)) return;
        if (rosterSignalled(state)) {
            settle(state, cfg, "roster_signalled");
            return;
        }
        advanceIfSettled(state, now, elapsed, cfg);
    }

    private static boolean holdsPhase(ThreadState state) {
        return state.holdsForTurns() || state.peerCalls.holding();
    }

    private boolean heldOrAdvancedAfterReadings(ThreadState state, PhaseSettle cfg) {
        if (holdsPhase(state)) {
            return true;
        }
        var waited = state.readings.takeSettled(state.phase.name());
        waited.ifPresent(basis -> advance(state, cfg, basis));
        return waited.isPresent();
    }

    private void settle(ThreadState state, PhaseSettle cfg, String basis) {
        if (!reading.begin(state, basis)) {
            advance(state, cfg, basis);
        }
    }

    private void advance(ThreadState state, PhaseSettle cfg, String basis) {
        events.get().settled(state, basis);
        cfg.advance().run();
    }

    private void advanceIfSettled(ThreadState state, Instant now, long elapsed, PhaseSettle cfg) {
        if (hasSubstantiveSignal(state) && isQuiet(state, now)) {
            advance(state, cfg, "quiet");
            return;
        }
        if (!state.pendingEvaluations.isEmpty()) return;
        settle(state, cfg, "no_pending");
    }

    String decisionCall(ThreadState state, String prompt) {
        var result = chatService.simpleLlmCallWithTokens(systemPromptFor(state), prompt);
        recordPlacedCall(state, PHASE_SELECTION, result);
        return result.text();
    }

    private void runSynthesis(ThreadState state, Instant synthesisStart) {
        String stored = storedResultsForSynthesis(state, synthesisStart);
        if (stored == null) {
            return;
        }
        String threadText = ManifestText.strip(formatThread(state), false) + stored;
        var synthesisResult = synthesize(systemPromptFor(state), threadText, state.threadId);
        completeSynthesisPhase(state, resolveChannel(state), synthesisResult.text(), synthesisStart, "synthesized");
    }

    private String storedResultsForSynthesis(ThreadState state, Instant synthesisStart) {
        if (!DiscussionFacts.noData(discussionMessages(state))) {
            return UnreadResults.view(state.messages, () -> storedSource(state), Set.of(), state.readings.readKeys(),
                    state.readings.silentKeys());
        }
        var read = new StoredResults(natsProvider, chatService).read(state.threadId);
        if (read.status() == StoredResults.Status.READ) {
            return "\n" + read.text() + UnreadResults.view(state.messages, () -> storedSource(state), read.whole(),
                    state.readings.readKeys(), state.readings.silentKeys());
        }
        closeWith(state, synthesisStart, DiscussionFacts.noDataAnswer(state.userQuery, read.status()), "no_data");
        return null;
    }

    private String ceilingAnswer(ThreadState state) {
        return state.phase == Phase.RATIFY && state.ratify.active()
                ? state.ratify.releaseText() : buildFallbackResponse(state) + notReadNotice(state);
    }

    static class ThreadState {
        final ReadState readings = new ReadState();

        boolean holdsForTurns() {
            return recheck.inProgress() || readings.inProgress();
        }
    }
}
