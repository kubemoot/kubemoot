package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.modelserver.ModelCandidates.Ranking;
import org.junit.jupiter.api.Test;

import java.lang.reflect.Field;
import java.lang.reflect.Modifier;
import java.util.List;
import java.util.Map;
import java.util.concurrent.Callable;
import java.util.concurrent.Executors;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** Why a model was chosen belongs to the call that chose it, never to the shared service. */
class ChatServiceModelReasonTest {

    @Test
    void theServiceHoldsNoPerCallReasonsInAField() {
        for (Field f : ChatService.class.getDeclaredFields()) {
            boolean mutableMap = Map.class.isAssignableFrom(f.getType()) && !Modifier.isFinal(f.getModifiers());
            assertFalse(mutableMap, "a replaceable map field would let one call's reasons reach another: " + f.getName());
            assertFalse(f.getName().toLowerCase().contains("modelreasons"), f.getName());
        }
    }

    @Test
    void twoCallsRankedAtOnceEachKeepTheirOwnReason() throws Exception {
        var a = new Ranking("m", List.of(), Map.of("m", "review-measured+90 (n=12)"));
        var b = new Ranking("m", List.of(), Map.of("m", "size+50 (no evidence)"));
        var pool = Executors.newFixedThreadPool(8);
        try {
            List<Callable<String>> calls = new java.util.ArrayList<>();
            for (int i = 0; i < 200; i++) {
                var r = i % 2 == 0 ? a : b;
                calls.add(() -> r.reasonFor("m"));
            }
            var results = pool.invokeAll(calls);
            for (int i = 0; i < results.size(); i++) {
                assertEquals(i % 2 == 0 ? "review-measured+90 (n=12)" : "size+50 (no evidence)", results.get(i).get());
            }
        } finally {
            pool.shutdownNow();
        }
    }

    @Test
    void aHeldPlanedModelOutsideTheRankingIsAnExplorationOnlyForExplorableWork() {
        var ranking = new Ranking("big", List.of("mid"), Map.of("big", "x", "mid", "y", "tiny", "z"));
        assertTrue(ChatService.explorationPick(ranking, "tiny", "gather"));
        assertFalse(ChatService.explorationPick(ranking, "tiny", "fact-check"));
        assertFalse(ChatService.explorationPick(ranking, "mid", "gather"), "an accepted model is a plain pick");
        assertFalse(ChatService.explorationPick(new Ranking("big", List.of()), "tiny", "gather"), "no reasons, no quality scoring");
    }
}
