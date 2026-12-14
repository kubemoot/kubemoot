package ai.kubemoot.placement;

public class PlacementResource {

    public Response place(JsonNode body) {
        return timed("place", () -> {
            Result result0 = engine.place(parse(body));
            var exhausted = budget.check(body.path(WireFields.NAMESPACE).asText(""));
            if (exhausted.isPresent()) {
                count("place", WireFields.BUDGET_EXHAUSTED);
                return Response.status(Response.Status.CONFLICT).entity(budgetRefusal(exhausted.get())).build();
            }
            Result result = engine.place(parse(body));
            count("place", result.reply() != null ? "placed" : result.refusal().code());
            if (result.reply() != null) {
                return Response.ok(PlacementWire.replyJson(mapper, result.reply())).build();
            }
            return Response.status(Response.Status.CONFLICT)
                    .entity(PlacementWire.refusalJson(mapper, result.refusal())).build();
        });
    }

    /** The refusal body of a call the Moot's budget stops: the dimension, the figures and when the window resets. */
    private ObjectNode budgetRefusal(MootBudgetLedger.Exhausted e) {
        String resets = java.time.Instant.ofEpochMilli(e.resetsAtMs()).toString();
        ObjectNode n = mapper.createObjectNode();
        n.put("code", WireFields.BUDGET_EXHAUSTED);
        n.put(WireFields.REASON, "the Moot's " + e.dimension() + " budget is used (" + e.used() + " of "
                + e.limit() + "); the window resets at " + resets);
        n.put(WireFields.DIMENSION, e.dimension());
        n.put(WireFields.USED, e.used());
        n.put(WireFields.LIMIT, e.limit());
        n.put(WireFields.RESETS_AT, resets);
        return n;
    }
}
