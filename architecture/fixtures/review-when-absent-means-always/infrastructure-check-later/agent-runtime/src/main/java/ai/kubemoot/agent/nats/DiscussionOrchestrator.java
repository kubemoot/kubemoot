package ai.kubemoot.agent.nats;

class DiscussionOrchestrator {

    private Optional<String> reasonToSkipReview(ThreadState state) {
        var byWhen = skipByReviewWhen(state);
        if (byWhen.isPresent()) {
            return byWhen;
        }
        var unanimous = unanimousCause(state);
        if (unanimous.isPresent()) {
            return Optional.of("infrastructure_failure");
        }
        return Optional.empty();
    }

    private Optional<String> skipByReviewWhen(ThreadState state) {
        var when = reviewPolicy.when();
        boolean skip = when == ReviewConvening.When.NEVER;
        if (!skip) {
            return Optional.empty();
        }
        var reason = REVIEW_OFF;
        return Optional.of(reason);
    }
}
