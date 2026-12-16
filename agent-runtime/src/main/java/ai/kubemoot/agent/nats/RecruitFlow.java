package ai.kubemoot.agent.nats;

import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;

/**
 * The coordinator's side of a request for help: the thread holds until the operator's status says the help is there
 * or is not coming, and an independent sub-crew is briefed through the Moot's door as a peer call once it is Ready.
 * Nothing here waits a set time and nothing matches words: every step follows a status the operator wrote.
 */
final class RecruitFlow {

    /** The thread a request serves, and who asked: ids only, plus the person's question. */
    record Turn(String threadId, String conversationId, String principalId, String userQuery) {}

    /** Asks another crew a question through the door: the peer call. */
    @FunctionalInterface
    interface Briefer {
        void ask(Turn turn, String crew, String brief);
    }

    private final Briefer briefer;
    /** The briefs of sub-crew requests, kept until the sub-crew is Ready; never sent anywhere else. */
    private final Map<String, String> briefs = new ConcurrentHashMap<>();

    RecruitFlow(Briefer briefer) {
        this.briefer = briefer;
    }

    /**
     * Notes a request the coordinator made through its request_help tool: the thread holds until the operator's
     * status says the help is there or is not coming, and a sub-crew's brief is kept until it is Ready.
     */
    void expect(RecruitHold hold, String requestId, String brief) {
        hold.begin(requestId);
        if (brief != null && !brief.isBlank()) {
            briefs.put(requestId, brief);
        }
    }

    /**
     * Applies the operator's status of a request. The hold ends when the help is there or is not coming; a Ready
     * sub-crew is briefed with the brief the coordinator wrote, once.
     */
    void onStatus(RecruitHold hold, Turn turn, RecruitStatus status) {
        if (!hold.has(status.requestId())) {
            return;
        }
        if (status.isReady() && !status.crew().isBlank()) {
            // Brief first: the door's peer call holds the thread from its own message, so the thread is never
            // released between the sub-crew being ready and the call being made.
            String brief = briefs.remove(status.requestId());
            if (brief != null) {
                briefer.ask(turn, status.crew(), brief);
            }
        }
        hold.apply(status.requestId(), status.phase());
        if (status.endedWithoutHelp()) {
            briefs.remove(status.requestId());
        }
    }
}
