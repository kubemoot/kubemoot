package ai.kubemoot.agent.nats;

final class RecruitRequest {
    String toJson(Node n) {
        n.put("requestId", requestId);
        n.put("threadId", threadId);
        n.put("purpose", purpose);
        n.put("principalId", principalId);
        n.put("requesterHash", requesterHash);
        return n.toString();
    }
}
