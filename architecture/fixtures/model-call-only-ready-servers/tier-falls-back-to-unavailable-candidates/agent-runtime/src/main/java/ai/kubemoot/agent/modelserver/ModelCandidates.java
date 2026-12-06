public final class ModelCandidates {
    Ranking rank(Scoring scoring) {
        Ranking base = guard(scoring).onlyAvailable(scoring.available(), bound);
        return base;
    }
    private static List<Candidate> tierOf(List<Candidate> ranked, Scoring scoring) {
        return bestTier(available.isEmpty() ? ranked : available);
    }
}
