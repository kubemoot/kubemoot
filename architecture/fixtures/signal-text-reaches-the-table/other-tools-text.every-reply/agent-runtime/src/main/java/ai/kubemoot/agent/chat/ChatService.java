package ai.kubemoot.agent.chat;

public class ChatService {
    private ChatResult directLlmCallForCaller(ChatRequest request, boolean skipRag, boolean toolerRawOutput,
                                              ai.kubemoot.agent.modelserver.CapacityWait wait) {
        var conversation = conversations.computeIfAbsent(request.conversationId(), Conversation::new);

        // Query RAG for context (skip in discussion path where thread provides context)
        String ragContext = skipRag ? null : ragClient.queryForContext(request.retrievalText());

        // Build message list
        List<ChatMessage> messages = new ArrayList<>();
        String systemPromptText = buildSystemMessage(ragContext, request.discussionThreadId(), request.retrievalText(),
                request.requester(), request.caller() == null ? null : request.caller().principal());
        if (!systemPromptText.isEmpty()) {
            messages.add(new SystemMessage(systemPromptText));
        }
        messages.addAll(conversation.getMessages());
        var userMessage = new UserMessage(request.message());
        messages.add(userMessage);
        conversation.addMessage(userMessage);

        // JIT server selection is hoisted OUT of callWithToolLoop so
        // observed latency can be recorded in a finally block — including
        // for the failure path. Previous version only recorded on success,
        // so slow-and-failed calls (the most important signal to capture)
        // were never observed, defeating the self-correcting purpose of
        // the feedback loop. A failed call that goes unrecorded lets the
        // scheduler pick the same server again.
        // Phase D: estimate this call's KV-cache need from the prompt's
        // char count so the predictor can gate against in-flight + this-call
        // KV pressure. Crude chars/4 with a safety pad; tighter accuracy
        // via real tokenizer comes in Phase D2 (operator /api/show probe).
        int promptCharCount = PromptSize.chars(messages, loopSpecs());
        MullingPick pick = pickMullingChatModel(promptCharCount, wait, request.discussionThreadId(),
                CallObservation.KIND_TOOL_TURN);
        String serverName = pick.serverName();
        // Outbound wire trace: the exact model + endpoint this call will send to
        // Ollama. Pair with OLLAMA_DEBUG on the server to confirm the wire model
        // matches what the scheduler intended (this line records what the runtime believes it sent).
        log.info("OUTBOUND inference (tool-loop): agent={} endpoint={} model={} server={} reason={}",
                properties.agentName(), pick.endpoint(), pick.modelName(),
                serverName.isEmpty() ? "static" : serverName, pick.pickReason());
        var callStart = Stopwatch.start();
        ToolLoopResult loopResult;
        ToolCallLedger ledger = null;
        // Stays true for any Throwable escaping the loop (timeouts, 5xx, ToolCallFailure
        // with an infrastructure cause, or an Error): the circuit-breaker input.
        boolean callFailed = true;
        // counts every request the loop sends, so a loop that fails part way still reports what it used
        var tally = new ai.kubemoot.agent.modelserver.UsageTally();
        try (var requesterScope = RequesterScope.bind(request.requester());
             var callerScope = CallerScope.bind(request.caller());
             var workspaceScope = WorkspaceScope.bind(threadPrefixOf(request.discussionThreadId()))) {
            ledger = loopLedger(request.discussionThreadId(), toolerRawOutput, readersWindow(pick));
            loopResult = callWithToolLoop(messages,
                    tally.counting(observed(pick, CallObservation.KIND_TOOL_TURN)),
                    serverName, pick.pickReason(), toolerRawOutput, contextLengthOf(pick), ledger,
                    threadEndOf(wait));
            callFailed = false;
        } catch (TurnStoppedException e) {
            callFailed = false; // the discussion ended: nothing is wrong with the server
            throw e;
        } finally {
            // ALWAYS record observed latency, even on ToolCallFailure -
            // the failed-call duration is exactly the signal we need to
            // steer subsequent picks away from the bad server.
            long callDurationMs = callStart.elapsedMs();
            recordSchedulerOutcome(pick, serverName, callDurationMs, callFailed, tally.total());
        }
        heartbeatService.recordInference();

        // Persist any REMEMBER: directives the agent emitted (durable facts it
        // learned this turn) to crew working memory, and strip them from the
        // user-facing text — they are control directives, not content.
        String text = loopResult.text();
        String beside = loopResult.beside();
        if (crewMemory != null) {
            // Facts come only from what the model itself wrote, never from tool output.
            // The person a fact is about is the turn's verified principal, set from the thread, never by the model.
            crewMemory.persistDirectives(loopResult.modelText(), properties.agentName(), learnedIn(request),
                    request.caller() == null ? null : request.caller().principal());
            if (!loopResult.contributionIsToolOutput()) {
                text = crewMemory.stripDirectives(text);
                beside = crewMemory.stripDirectives(beside);
            }
        }

        text = posted(loopResult, request, text);

        conversation.addMessage(new AiMessage(remembered(loopResult, ledger, toolerRawOutput, beside, text)));
        return new ChatResult(request.conversationId(), text, pick.modelName(), null,
                loopResult.inputTokens(), loopResult.outputTokens(),
                serverName, loopResult.pickReason(), pick.evicted(),
                List.of(new ModelUse(pick.modelName(), serverName, pick.call())),
                filesAndGrounding(loopResult, ledger), loopResult.tools(), beside);
    }

    ToolLoopResult callWithToolLoop(List<ChatMessage> messages,
                                     ChatModel modelForThisCall,
                                     String serverName,
                                     String pickReason,
                                     boolean toolerRawOutput,
                                     long contextLength,
                                     ToolCallLedger ledger,
                                     BooleanSupplier turnEnded) {
        refreshTools();
        ToolLoopState state = new ToolLoopState(messages);
        state.ledger = ledger;
        state.turnEnded = turnEnded;
        int maxIterations = properties.model().maxToolIterations();

        // Wall-clock deadline for the entire loop — bounds elapsed time
        // across slow iterations. See MAX_LOOP_WALL_CLOCK_MS for rationale.
        var loopStart = Stopwatch.start();

        for (int i = 0; i < maxIterations; i++) {
            var result = toolLoopIteration(state, modelForThisCall, serverName, pickReason,
                    toolerRawOutput, contextLength, loopStart, i);
            if (result.isPresent()) {
                return withCutOffNote(withSignalText(result.get(), state), state).withTools(state.outcome());
            }
        }

        boolean reported = !toolerHoldsOutput(state, toolerRawOutput)
                && askForClosingReport(state, modelForThisCall, contextLength, loopStart, maxIterations);
        var exhausted = exhaustedIterationsResult(state, maxIterations, toolerRawOutput, reported,
                serverName, pickReason);
        return withCutOffNote(withSignalText(exhausted, state), state).withTools(state.outcome());
    }

    private static ToolLoopResult withSignalText(ToolLoopResult result, ToolLoopState state) {
        String beside = TurnContribution.beside(state.signalTexts);
        boolean rawOutput = result.contributionIsToolOutput();
        if (beside.isEmpty() || (rawOutput && state.ledger == null)) {
            return result;
        }
        return result.carrying(rawOutput ? "" : result.text(), beside);
    }

    private void keepSignalText(AiMessage reply, ToolLoopState state, SignalScope scope) {
        if (scope == null || reply.toolExecutionRequests().stream().noneMatch(r -> scope.handles(r.name()))) {
            return;
        }
        String said = TurnContribution.carried(reply.text());
        // Only the instructions repeated whole are dropped: a report that quotes them is still a report.
        if (said.isEmpty() || TurnContribution.sameText(said, loadSystemPrompt())) {
            return;
        }
        state.signalTexts.add(state.replyCut ? said + "\n\n" + cutNote() : said);
    }

    private void executeToolCalls(AiMessage aiMessage, ToolLoopState state, long contextLength,
                                  boolean toolerRawOutput) {
        long promptTokens = contextLength <= 0 ? 0 : PromptSize.nextPromptTokens(state.allMessages,
                loopSpecs(), state.lastPromptTokens, state.lastReplyTokens, state.messagesAtLastCall,
                charsPerToken);
        var budget = new ToolResultBudget(contextLength, promptTokens, charsPerToken);
        var signalScope = SignalScope.current();
        keepSignalText(aiMessage, state, signalScope);
        state.signalTexts.add(TurnContribution.carried(aiMessage.text()));
        for (var toolRequest : aiMessage.toolExecutionRequests()) {
            state.stopIfEnded();
            if (signalScope != null && signalScope.handles(toolRequest.name())) {
                recordSignalCall(toolRequest, state, signalScope);
            } else if (state.cutOffTools.containsKey(toolRequest.name())) {
                refuseCutOffTool(toolRequest, state);
            } else if (state.repeatGuard.refuses(toolRequest.name(), toolRequest.arguments())) {
                refuseRepeatedCall(toolRequest, state, toolerRawOutput);
            } else {
                executeToolCall(toolRequest, state, budget, toolerRawOutput, contextLength);
            }
        }
    }

    static final class ToolLoopState {
        final List<String> signalTexts = new ArrayList<>();
    }
}
