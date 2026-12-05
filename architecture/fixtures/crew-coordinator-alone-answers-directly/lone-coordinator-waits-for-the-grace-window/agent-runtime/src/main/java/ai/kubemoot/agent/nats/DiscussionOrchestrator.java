class DiscussionOrchestrator {
    private void transitionToEvaluating(ThreadState state) {
        // Once per thread: the phase stays ADVISORY until the task below claims the edge, and the checker ticks meanwhile.
        if (!state.advisoryDispatched.compareAndSet(false, true)) return;
        try {
            // The crew lookup (a lock and a KV read) runs on the llmExecutor, never on the phase checker.
            submitLlm(() -> leaveAdvisory(state));
        } catch (RuntimeException e) {
            state.advisoryDispatched.set(false); // nothing is queued: a later tick may dispatch again
            throw e;
        }
    }

    private void leaveAdvisory(ThreadState state) {
        boolean alone = crewHasNoMembers(loadCrewResumes());
        if (!state.claimAdvisory(alone ? Phase.SYNTHESIZING : Phase.EVALUATING)) {
            state.advisoryDispatched.set(false);
            log.info("Thread {} left ADVISORY before its edge ran (phase {}); nothing started", state.threadId, state.phase);
            return;
        }
        if (alone) {
            runCoordinatorAlone(state);
            return;
        }
        enterEvaluating(state);
        runAdvisoryGeneration(state);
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

    private void runCoordinatorAlone(ThreadState state) {
        log.info("Thread {} - the crew has no member besides the coordinator; answering directly", state.threadId);
        state.synthesisPromptTooLarge = false;
        state.phase = Phase.EVALUATING;
        state.advisoryModelUse.set(null);
        state.memberTasks.set(MemberTasks.NONE);
        ReasoningResult reasoning = answerDirectlyEnabled ? runReasoningSelectBrief(state, NO_OTHER_AGENTS) : null;
        if (answerDirectlyIfChosen(state, reasoning)) {
            return;
        }
        // enterPhase records the phase in the trace and the event log, as the direct answer does
        transitionToSynthesis(state, "coordinator_alone");
    }

    private boolean answerDirectlyIfChosen(ThreadState state, ReasoningResult reasoning) {
        if (!shouldAnswerDirectly(reasoning, answerDirectlyEnabled)) {
            return false;
        }
        state.advisoryInputTokens = reasoning.inputTokens();
        state.advisoryOutputTokens = reasoning.outputTokens();
        state.advisoryPending.set(false);
        answerDirectly(state, reasoning);
        return true;
    }

    private void runAdvisoryGeneration(ThreadState state) {
        state.advisoryModelUse.set(null);
        state.memberTasks.set(MemberTasks.NONE);
        try {
            // Pre-filter, then reason: the resume vector search ranks the crew by
            // similarity to the question and returns the top-K; the coordinator reasons
            // + briefs over that narrow candidate set rather than all 23 agents (recall
            // from the search, precision from the LLM). When the resume search is
            // unavailable or empty, the catalog widens to the full crew.
            List<String> candidates = preFilterCandidates(state);
            String catalog = buildAdvisoryCatalog(loadCrewResumes(), candidates);
            ReasoningResult reasoning = null;
            if (catalog != null && !catalog.isEmpty()) {
                reasoning = runReasoningSelectBrief(state, catalog);
            } else {
                log.info("Thread {} - no crew capability catalog available, skipping reasoning select+brief",
                        state.threadId);
            }

            AdvisoryOutcome outcome;
            if (reasoning != null && !reasoning.selected().isEmpty()) {
                outcome = applyReasoningSelection(state, reasoning);
            } else if (answerDirectlyIfChosen(state, reasoning)) {
                // Reasoning SUCCEEDED but deliberately selected NO toolers: the coordinator
                // can answer this itself (general knowledge) and its brief IS that answer.
                // Distinct from a reasoning FAILURE (null), which falls back below. Gated by
                // kubemoot.discuss.answer-directly: a single-specialist crew (the fitness
                // judge) disables it so the coordinator always delegates to its specialist
                // instead of answering a coordinator-answerable-looking embedded question.
                // See [[Coordinator Empty Selection Treated As Failure]].
                return;
            } else {
                outcome = selectViaFallback(state);
            }

            state.advisoryContent = outcome.wisdom();
            state.advisoryTechnologies = new CopyOnWriteArrayList<>(outcome.technologies());
            state.primaryChannel = classifyChannelFromAdvisory(outcome.technologies());
            boolean logged = events.get().subcommitteeConvened(state, reasoning, outcome);

            metrics.advisoryCompleted(Duration.ofMillis(outcome.inferenceMs()));
            log.info("Thread {} advisory done in {}ms: technologies={}, layers={}, channel={}",
                    state.threadId, outcome.inferenceMs(), outcome.technologies(), outcome.layers(),
                    state.primaryChannel);

            if (!logged) return;
            announceSubcommittee(state, outcome.technologies(), outcome.layers(), outcome.wisdom(),
                    outcome.inferenceMs());
            log.info("Thread {} evaluation clock reset after advisory_ready ({}ms advisory)",
                    state.threadId, outcome.inferenceMs());

        } catch (Exception e) {
            log.warn("Advisory generation failed for thread {}: {}", state.threadId, LogContent.reason(e));
            // Still publish advisory_ready without advisory content, and reset the clock so
            // toolers get a full evaluation window.
            if (events.get().advisoryFailed(state)) {
                releaseToolers(state, List.of(), "Advisory generation failed");
            }
        }
    }
}
