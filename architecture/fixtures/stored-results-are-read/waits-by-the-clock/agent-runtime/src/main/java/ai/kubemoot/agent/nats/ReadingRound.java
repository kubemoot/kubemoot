package ai.kubemoot.agent.nats;

final class ReadingRound {

    static final String RESUME_READS = "readsWorkspace";

    boolean begin(ThreadState state, String basis) {
        if (state.readings.decided() || state.messages.stream().allMatch(m -> m.unread().isEmpty())) {
            return false;
        }
        Map<String, String> readers = readers(coordinator.loadCrewResumes());
        if (readers.isEmpty() || !state.readings.claim(state.phase.name(), basis)) {
            return false;
        }
        coordinator.submitLlm(() -> decide(state, basis, readers));
        while (state.readings.inProgress()) {
            Thread.sleep(500);
        }
        return true;
    }

    private Map<String, String> readers(String resumes) {
        var readers = new LinkedHashMap<String, String>();
        StreamSupport.stream(MAPPER.readTree(resumes).spliterator(), false)
                .filter(n -> n.path(RESUME_READS).asBoolean(false))
                .forEach(n -> readers.put(n.path("name").asText(""), catalogLine(n)));
        return readers;
    }

    private void decide(ThreadState state, String basis, Map<String, String> readers) {
        var tasks = ask(state, coordinator.unreadGroups(state), readers);
        state.readings.decided(state.readings.question(), tasks);
        send(state);
    }

    private List<ReadingTask> ask(ThreadState state, List<UnreadResults.Unread> groups,
                                  Map<String, String> readers) {
        String prompt = ReadingDecision.prompt(state.userQuery, groups, String.join("", readers.values()));
        var reply = coordinator.decisionCall(state, prompt);
        JsonNode answer = MAPPER.readTree(DiscussionOrchestrator.stripCodeFence(reply));
        return ReadingDecision.tasks(answer, readers.keySet(), groups, state.readings.question());
    }

    private void send(ThreadState state) {
        for (var task : state.readings.startable()) {
            long deadline = coordinator.openTurnDeadline(state, task.reader());
            state.readings.markSent(task.id());
            publish(state, task, deadline);
        }
    }

    void signalled(ThreadState state, String agent, String signal, JsonNode msg) {
        String task = msg.path("metadata").path("reading").asText("");
        if (state.readings.isOpenTo(task, agent)) {
            if (reportsNothing(signal, msg)) {
                state.readings.closeWithoutFinding(task, state.readings.readBy(task, readKeys(msg)));
            } else {
                state.readings.close(task, state.readings.readBy(task, readKeys(msg)));
            }
            send(state);
        }
    }

    void ended(ThreadState state, String agent) {
        state.readings.sentTo(agent).ifPresent(task -> {
            state.readings.close(task, List.of());
            send(state);
        });
    }
}
