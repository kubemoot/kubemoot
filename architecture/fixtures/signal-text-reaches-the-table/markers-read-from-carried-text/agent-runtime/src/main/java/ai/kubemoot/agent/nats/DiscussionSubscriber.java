package ai.kubemoot.agent.nats;

public class DiscussionSubscriber {
    static final int STATEMENT_MAX_CHARS = 24_000;

    private boolean hasNoContributionToPublish(String threadId, ChatService.ChatResult result) {
        if (closedThreads.contains(threadId)) {
            log.info("Thread {} closed during mulling - {} publishing late stand_aside",
                    threadId, properties.agentName());
            return true;
        }
        if (result == null || TurnContribution.join(result.beside(), result.response()).isEmpty()) {
            log.warn("No response from mulling for thread {} - publishing stand_aside", threadId);
            return true;
        }
        return false;
    }

    private void publishVerdict(String subject, String threadId, ChatService.ChatResult result, SignalCall verdict,
                                SignalTiming timing, String gpuLabel, ai.kubemoot.agent.chat.ModelUse triageUse) {
        var finding = result == null ? new SignalVerdicts.Finding("", "")
                : new SignalVerdicts.Finding(result.response(), result.files(), result.tools(), result.beside());
        var published = SignalVerdicts.of(verdict, finding, declaredSignals.isTerminal(verdict.kind()),
                declaredSignals.startsRecheck(verdict.kind()));
        var meta = new HashMap<String, Object>(ModelAttribution.withEarlierCall(findingMetadata(result), triageUse));
        meta.putAll(published.metadata());
        log.info("Agent {} signalled {} for thread {}", properties.agentName(), verdict.kind(), threadId);
        publishSignal(subject, threadId, published.signal(), published.content(), timing, gpuLabel, meta);
    }

    private void publishFromReplyText(String subject, String threadId, ChatService.ChatResult result,
                                      SignalTiming timing, String gpuLabel, ai.kubemoot.agent.chat.ModelUse triageUse) {
        // The accelerator label should reflect WHERE this inference actually ran - the
        // JIT-selected server - not the agent's static reconcile-time
        // endpoint. Fall
        // back to the static label when no JIT pick was made (selector unwired
        // / static fallback). See [[Per-Call Server Attribution]].
        var ranOn = ModelAttribution.withEarlierCall(ranOn(result), triageUse);

        if (hasNoContributionToPublish(threadId, result)) {
            publishSignal(subject, threadId, SIGNAL_STAND_ASIDE, "", timing, gpuLabel, ranOn);
            return;
        }

        String content = result.response();

        if (TurnContribution.join(result.beside(), content).contains(NOTHING_TO_ADD)) {
            log.debug("Agent {} standing aside after mulling for thread {}", properties.agentName(), threadId);
            publishSignal(subject, threadId, SIGNAL_STAND_ASIDE, "", timing, gpuLabel, ranOn);
            return;
        }

        if (content.startsWith("TOOL_GAP:")) {
            String toolNeed = content.substring("TOOL_GAP:".length()).trim();
            log.info("Agent {} reported tool gap for thread {}: {}", properties.agentName(), threadId, toolNeed);
            publishSignal(subject, threadId, SIGNAL_CONCERN, toolNeed, timing, gpuLabel,
                    ModelAttribution.withEarlierCall(findingMetadata(result), triageUse));
            return;
        }

        var concern = statedConcern(content);
        if (concern != null) {
            log.info("Agent {} raised a concern for thread {}", properties.agentName(), threadId);
            publishSignal(subject, threadId, SIGNAL_CONCERN,
                    contribution(TurnContribution.leading(concern, result.beside()), result.files()), timing, gpuLabel,
                    ModelAttribution.withEarlierCall(findingMetadata(result), triageUse));
            return;
        }

        publishSignal(subject, threadId, SIGNAL_AGREE,
                contribution(TurnContribution.join(result.beside(), content), result.files()), timing, gpuLabel,
                ModelAttribution.withEarlierCall(findingMetadata(result), triageUse));
    }

    static String contribution(String statement, String files) {
        String stated = truncate(statement == null ? "" : statement, STATEMENT_MAX_CHARS);
        if (files == null || files.isBlank()) {
            return stated;
        }
        return stated.isEmpty() ? files : stated + "\n\n" + files;
    }
}
