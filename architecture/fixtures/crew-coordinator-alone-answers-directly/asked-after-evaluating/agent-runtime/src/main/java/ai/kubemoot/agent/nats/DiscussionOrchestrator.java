class DiscussionOrchestrator {
    private void transitionToEvaluating(ThreadState state) {
        state.phase = Phase.EVALUATING;
        if (crewHasNoMembers(loadCrewResumes())) {
            transitionToCoordinatorAlone(state);
            return;
        }
        state.phase = Phase.EVALUATING;
        state.phaseStarted = Instant.now();
        state.advisoryPending.set(true);
        enterPhase(state, PHASE_ADVISORY);

        log.info("Thread {} → EVALUATING phase (coordinator reasoning select+brief)", state.threadId);

        submitLlm(() -> runAdvisoryGeneration(state));
    }

    static boolean crewHasNoMembers(String rawResumes) {
        if (rawResumes == null || rawResumes.isBlank()) return false;
        try {
            var arr = mapper.readTree(rawResumes);
            if (!arr.isArray()) return false;
            for (var node : arr) {
                if (!isSkillNode(node) && !node.path(FIELD_NAME).asText("").isEmpty()) return false;
            }
            return true;
        } catch (Exception e) {
            return false;
        }
    }

    private void transitionToCoordinatorAlone(ThreadState state) {
        state.phase = Phase.SYNTHESIZING;
        state.phaseStarted = Instant.now();
        log.info("Thread {} - the crew has no member besides the coordinator; answering directly", state.threadId);
        submitLlm(() -> runCoordinatorAlone(state));
    }

    private void runCoordinatorAlone(ThreadState state) {
        state.advisoryModelUse.set(null);
        state.memberTasks.set(MemberTasks.NONE);
        ReasoningResult reasoning = runReasoningSelectBrief(state, NO_OTHER_AGENTS);
        if (reasoning != null && reasoning.selected().isEmpty() && !reasoning.brief().isBlank()) {
            state.advisoryInputTokens = reasoning.inputTokens();
            state.advisoryOutputTokens = reasoning.outputTokens();
            state.advisoryPending.set(false);
            answerDirectly(state, reasoning);
            return;
        }
        state.advisoryPending.set(false);
        transitionToSynthesis(state, "coordinator_alone");
    }
}
