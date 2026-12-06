public class ChatService {
    private Ranking rankPhase(String bound, List<ServerState> states) {
        if (states.isEmpty()) {
            return new Ranking(bound, List.of());
        }
        return phase.rank(bound, speed, ctx).onlyAvailable(ready, bound);
    }
}
