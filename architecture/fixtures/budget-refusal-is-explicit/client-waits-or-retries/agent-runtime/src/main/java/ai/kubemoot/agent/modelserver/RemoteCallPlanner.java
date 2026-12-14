package ai.kubemoot.agent.modelserver;

public class RemoteCallPlanner {

    public Optional<CallPlanner.Placement> place(CallPlanner.PlacementRequest request) {
        PlaceRequest wire = PlaceRequest.of(identity, "", "", policy, request);
        PlacementClient.Answer answer = guarded("place",
                () -> client.post(API + "/place", PlacementWire.requestJson(mapper, wire)));
        if (answer.status() == 409 && answer.body() != null
                && WireFields.BUDGET_EXHAUSTED.equals(answer.body().path("code").asText())) {
            // The Moot's limit is the answer: not busy, so no wait, no retry and no other server.
            JsonNode b = answer.body();
            return Optional.empty(); // BudgetExhaustedException(b.path(WireFields.DIMENSION).asText(), b.path(WireFields.USED).asLong(),
                    b.path(WireFields.LIMIT).asLong(), b.path(WireFields.RESETS_AT).asText());
        }
        if (answer.status() == 409 && answer.body() != null) {
            // Busy, or a refusal waiting cannot cure: the caller's own checks (the same code the
            // service ran) tell the two apart, exactly as for an in-process placement that found no room.
            log.debug("Placement service found no room: {}", answer.body());
            return Optional.empty();
        }
        return Optional.of(placement(answer, "place"));
    }
}
