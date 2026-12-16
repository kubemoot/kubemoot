package ai.kubemoot.agent.config;

import io.smallrye.config.ConfigMapping;
import io.smallrye.config.WithDefault;

import java.util.List;
import java.util.Optional;

/**
 * Configuration properties for the Kubemoot Agent Runtime.
 * All kubemoot.* properties are mapped here via SmallRye @ConfigMapping.
 * Environment variables are auto-mapped (e.g., KUBEMOOT_AGENT_NAME -> kubemoot.agent-name).
 */
@ConfigMapping(prefix = "kubemoot")
public interface AgentProperties {

    @WithDefault("kubemoot-agent")
    String agentName();

    @WithDefault("")
    String agentDescription();

    /**
     * Kubernetes namespace of this agent, from KUBEMOOT_NAMESPACE (the operator sets it
     * from the downward API). When absent, the service-account namespace file is used;
     * see {@link ai.kubemoot.agent.nats.CrewScope#fromProperties}. Every NATS subject and
     * key carries it first, so the same crew name runs in many namespaces without crosstalk.
     */
    Optional<String> namespace();

    /**
     * The kind of work this agent declares (gather, calculate, fact-check, answer or triage),
     * from KUBEMOOT_WORK (the operator sets it from the Agent's spec.work). Absent: the
     * runtime derives it from the discuss role; see {@link ai.kubemoot.agent.modelserver.AgentWork}.
     */
    Optional<String> work();

    /**
     * Crew this agent belongs to (e.g., "my-crew"). Scopes NATS subjects and keys
     * within the agent's namespace; see {@link ai.kubemoot.agent.nats.CrewScope}.
     */
    Optional<String> crew();

    /**
     * Crew Helm chart version (provenance), from KUBEMOOT_CREW_VERSION. The operator
     * sets it from the crew chart's kubemoot.ai/crew-version label; absent for
     * hand-applied crews. Recorded in thread_start metadata so a thread is
     * attributable to a specific crew version.
     */
    Optional<String> crewVersion();

    /**
     * The IANA time zone in which the crew states today's date for an asker whose client sent
     * none, from KUBEMOOT_DEFAULT_TIME_ZONE (the operator sets it from the Crew's
     * spec.defaultTimeZone). Absent: UTC. A name that is not an IANA zone is ignored.
     */
    Optional<String> defaultTimeZone();

    /**
     * Whether the turn context tells the agent who is asking (the caller's opaque handle and, when
     * the door stamped one, a label), from KUBEMOOT_EXPOSE_CALLER (the operator sets it from the
     * Crew's spec.discussion.identity.exposeToAgents). Off by default: no prompt changes, and the
     * handle reaches tool calls as data only.
     */
    @WithDefault("false")
    boolean exposeCaller();

    @WithDefault("chat")
    String agentType();

    Optional<String> systemPrompt();

    Optional<String> systemPromptFile();

    Model model();

    TriageModel triageModel();

    Gateway gateway();

    Nats nats();

    Discuss discuss();

    Onboarding onboarding();

    Rtfm rtfm();

    Heartbeat heartbeat();

    Memory memory();

    Scheduler scheduler();

    Optional<List<RagSource>> ragSources();

    Optional<List<McpServer>> mcpServers();

    Optional<List<String>> enabledTools();

    Optional<List<String>> disabledTools();

    ResumeSearch resumeSearch();

    interface ResumeSearch {
        /** Endpoint for the resume query service (set by operator as KUBEMOOT_RESUME_SEARCH_ENDPOINT). */
        Optional<String> endpoint();
    }

    interface Nats {
        Optional<String> url();
    }

    interface Discuss {
        Optional<String> channels();

        @WithDefault("30")
        int timeoutSeconds();

        /**
         * Number of candidate agents the vector resume pre-filter returns to NARROW the
         * catalog the coordinator reasons over (RAG recall; the reasoning call then
         * prunes for precision). Generous so a multi-domain question is not starved -
         * the coordinator can only select WITHIN this set. Also caps the fallback path,
         * where the similarity result is applied directly.
         */
        @WithDefault("10")
        int resumePreFilterTopK();

        @WithDefault("10")
        int maxInferencesPerMinute();

        @WithDefault("3")
        int maxContributionsPerThread();

        @WithDefault("true")
        boolean tooler();

        Optional<String> keywords();

        /** Relevance decision strategy. One of: keyword (default), llm, keyword-then-llm. */
        @WithDefault("keyword")
        String relevanceMode();

        /** Optional extra sentence appended to the LLM relevance prompt to bias toward this agent's domain. */
        Optional<String> relevancePromptHint();

        @WithDefault("medium")
        String priority();

        @WithDefault("5")
        int advisoryGraceSeconds();

        // Default is "generic" (NOT "tooler"): the raw-tool-output contract in
        // ChatService.callWithToolLoop fires only for role=="tooler", so emitting
        // raw tool results instead of a reasoned answer must be OPT-IN via an
        // explicit discussRole: tooler. A roleless agent that calls a tool (the
        // fitness judge calling collect_scenario, then reasoning to its verdict)
        // reasons to its own text - defaulting to "tooler" made the judge dump the
        // raw scenario instead of a verdict ("no verdict after retries" -> all 0).
        // triggerTypesFor() only special-cases "analyst", so a "generic" role still
        // wakes on advisory_ready and evaluates; agree-counting excludes only
        // researchers, so a "generic" agree still counts as substantive.
        // NOTE: the default must be NON-EMPTY - SmallRye converts an empty-String
        // default to null and fails startup with SRCFG00040 on a non-Optional String.
        @WithDefault("generic")
        String role();

        @WithDefault("false")
        boolean coordinator();

        /**
         * Whether the coordinator may answer a turn DIRECTLY (selecting no toolers)
         * when its reasoning judges the question coordinator-answerable. On for
         * general crews where a coordinator-answerable question shouldn't wake
         * the whole crew. MUST be off (KUBEMOOT_DISCUSS_ANSWER_DIRECTLY=false) for a
         * single-specialist crew like the fitness judge, whose coordinator must ALWAYS
         * delegate to its specialist: otherwise it answers a coordinator-answerable-
         * looking EMBEDDED question (a concept/gotcha scoring doc) instead of producing
         * the structured verdict, yielding errJudgeNoVerdict.
         */
        @WithDefault("true")
        boolean answerDirectly();

        /**
         * Cross-cutting analyst agents (comma-separated names) that must ALWAYS be a
         * candidate for reasoning-select, regardless of the domain RAG pre-filter rank.
         * A domain-agnostic capability (compute: counting, sorting, math) loses a domain
         * similarity contest and is filtered out before selection; unioning it into the
         * candidate set lets the reasoning LLM decide whether the question needs it. Set
         * on the coordinator (KUBEMOOT_DISCUSS_ALWAYS_CANDIDATE_AGENTS). Optional per the
         * empty-string-becomes-null gotcha (SRCFG00040).
         */
        Optional<String> alwaysCandidateAgents();

        /**
         * Whether the crew declares any analyst-role agent. Set on the
         * coordinator (KUBEMOOT_DISCUSS_HAS_ANALYSTS) so it runs the REVIEW
         * phase (where analysts self-select) instead of taking the single-agree
         * fast path that would skip it.
         */
        @WithDefault("false")
        boolean hasAnalysts();

        /**
         * Which analysts review: {@code domain} (only analysts whose declared domains touch
         * the question or the gathered data) or {@code all} (the coordinator's own analyst
         * selection, else every analyst). Set on the coordinator
         * (KUBEMOOT_DISCUSS_REVIEW_CONVENE) from the crew's consensus archetype; absent means all.
         */
        Optional<String> reviewConvene();

        /**
         * Who reviews when {@code domain} matches no analyst: {@code primary} (the best-matching
         * analyst alone) or {@code all}. Set on the coordinator (KUBEMOOT_DISCUSS_REVIEW_FALLBACK);
         * absent means primary.
         */
        Optional<String> reviewFallback();

        /**
         * Whether an analyst that declares no domain reviews every discussion ({@code always}) or only
         * the ones where the coordinator selected it ({@code selected}) in {@code domain} mode. Set on
         * the coordinator (KUBEMOOT_DISCUSS_REVIEW_GENERALISTS); absent means always.
         */
        Optional<String> reviewGeneralists();

        /**
         * Whether the convened analysts review together ({@code together}) or the ones that declare no
         * domain review first and the ones that declare a domain after them ({@code generalistsFirst}).
         * Set on the coordinator (KUBEMOOT_DISCUSS_REVIEW_ORDER); absent means together.
         */
        Optional<String> reviewOrder();

        /**
         * When the review phase runs: {@code always}, {@code disagreement} (only when the evaluation
         * produced a concern, a block, a failure or differing verdicts) or {@code never}. Set on the
         * coordinator (KUBEMOOT_DISCUSS_REVIEW_WHEN); absent means always.
         */
        Optional<String> reviewWhen();

        /**
         * When the coordinator may ask for help: {@code never} or {@code gap}. Set on the coordinator
         * (KUBEMOOT_DISCUSS_RECRUIT_WHEN) from the crew's consensus archetype; absent or unknown means never.
         */
        Optional<String> recruitWhen();

        /** What a request asks for: {@code agent} (a seat) or {@code crew} (an independent sub-crew). KUBEMOOT_DISCUSS_RECRUIT_SCOPE. */
        Optional<String> recruitScope();

        /** The archetype signal that carries a request. KUBEMOOT_DISCUSS_RECRUIT_SIGNAL. */
        Optional<String> recruitSignal();

        /** Requests honored per discussion; the operator counts them again. KUBEMOOT_DISCUSS_RECRUIT_MAX_PER_DISCUSSION. */
        Optional<Integer> recruitMaxPerDiscussion();

        /**
         * Whether the contributors ratify the coordinator's draft before it is released
         * ({@code true} or {@code false}). Set on the coordinator
         * (KUBEMOOT_DISCUSS_RATIFY_ENABLED) from the crew's consensus archetype; absent means false (ratification is opt-in).
         */
        Optional<String> ratifyEnabled();

        /**
         * Most rounds the draft is put to the table (1 to 5): round 1 is the draft, each further
         * round a revision on the objections. Set on the coordinator
         * (KUBEMOOT_DISCUSS_RATIFY_MAX_ROUNDS); absent means 2.
         */
        Optional<Integer> ratifyMaxRounds();

        /**
         * Who ratifies: {@code contributors} or {@code crew}. Set on the coordinator
         * (KUBEMOOT_DISCUSS_RATIFY_ROSTER); absent means contributors.
         */
        Optional<String> ratifyRoster();

        /**
         * The kinds of signal the crew's archetype declares, as a JSON list of
         * {@code {name, meaning, terminal, addressed}}. Set on every agent
         * (KUBEMOOT_DISCUSS_SIGNALS) from the archetype; absent means the signal tool is not
         * offered and a verdict is read from the reply's opening words.
         */
        Optional<String> signals();

        /**
         * Most clarifying questions relayed per thread (0 turns the round off, so a question is
         * recorded as a concern). Set on the coordinator (KUBEMOOT_DISCUSS_RECHECK_MAX_ROUNDS)
         * from the archetype's recheck block; absent means 1.
         */
        Optional<Integer> recheckMaxRounds();

        @WithDefault("10")
        int advisoryTimeoutSeconds();

        @WithDefault("300")
        int evaluationTimeoutSeconds();

        @WithDefault("15")
        int reviewTimeoutSeconds();

        @WithDefault("90")
        int synthesisTimeoutSeconds();

        @WithDefault("20")
        int minEvalSeconds();

        @WithDefault("5")
        int settleSeconds();

        @WithDefault("10")
        int minReviewSeconds();

        Optional<String> jetstreamConsumer();

        Optional<String> triagePrompt();

        /** Seconds added on top of P90 before synthesizing a stand_aside for a stalled agent. */
        @WithDefault("10")
        int evalGraceSeconds();

        /** Maximum conversation turns kept for multi-turn follow-ups. */
        @WithDefault("10")
        int conversationMaxTurns();

        /** TTL in minutes for conversation history. */
        @WithDefault("1440")
        int conversationTtlMinutes();
    }

    interface Onboarding {
        /** This agent is the crew's onboarding agent: it proposes a server for a capability gap. */
        @WithDefault("false")
        boolean mode();

        /**
         * The crew has an onboarding agent. The coordinator offers the reply-onboard hint under an
         * answer that found a gap only when this is true, so the user is not told to reply to nobody.
         */
        @WithDefault("false")
        boolean enabled();

        @WithDefault("10")
        int gapDetectionTimeoutSeconds();
    }

    interface Rtfm {
        @WithDefault("false")
        boolean mode();
    }

    interface Heartbeat {
        @WithDefault("true")
        boolean enabled();

        /** Seconds between heartbeats; each heartbeat carries this value as intervalSeconds. */
        @WithDefault("60")
        int intervalSeconds();
    }

    /**
     * Crew memory settings the operator sets per agent
     * (KUBEMOOT_MEMORY_* env): whether memory is on, how many facts are shown, whether the crew keeps
     * facts about people, and where the store is. How long and how many facts are kept is the store settings.
     */
    interface Memory {
        @WithDefault("true")
        boolean enabled();

        @WithDefault("8")
        int injectLimit();

        /**
         * Whether the crew keeps facts about the people it talks to
         * (Crew.spec.memory.personScope.enabled). Off unless the installer opts in.
         */
        @WithDefault("false")
        boolean personScopeEnabled();

        /**
         * Whether the agent recalls the Moot's memory (KUBEMOOT_MEMORY_MOOT_READ). The operator turns it off for the
         * agents of an independent sub-crew formed with memory crew-only, so that crew's view does not rest on what
         * the table already holds.
         */
        @WithDefault("true")
        boolean mootRead();

        /** Where facts are kept: the Moot's store service. */
        Store store();

        /**
         * The Moot store service (KUBEMOOT_MEMORY_STORE_*). With no URL there is no memory: recall is
         * empty and nothing is kept.
         */
        interface Store {
            /** The store's base URL, for example {@code http://moot-store:8080}. Memory is off without it. */
            Optional<String> url();

            /** The projected ServiceAccount token (audience kubemoot-moot-store), re-read on every request. */
            @WithDefault("/var/run/secrets/kubemoot/moot-store/token")
            String tokenFile();

            @WithDefault("5000")
            int timeoutMillis();
        }
    }

    /**
     * Scheduler settings the operator sets per agent. {@code placementPolicy} comes from
     * KUBEMOOT_SCHEDULER_PLACEMENT_POLICY: the crew's CrewSchedulingPolicy
     * {@code spec.placementPolicy}, else KubemootConfig
     * {@code spec.defaults.scheduler.placementPolicy}; one of algorithm, learned, shadow.
     */
    interface Scheduler {
        @WithDefault("learned")
        String placementPolicy();
    }

    interface Gateway {
        @WithDefault("false")
        boolean enabled();

        Optional<String> endpoint();

        /**
         * The projected ServiceAccount token (KUBEMOOT_GATEWAY_TOKEN_FILE) the agent presents to the tool
         * gateway's proxy. When set, the endpoint is that proxy: tools are listed and called through its MCP
         * endpoint, which lists only what this agent's account may use. Unset, the endpoint is the gateway's own.
         */
        Optional<String> tokenFile();

        /**
         * The projected ServiceAccount token (KUBEMOOT_GATEWAY_PEER_TOKEN_FILE) bound to the audience of calls
         * between crews, which the agent presents on each tool call. The gateway sends it on to a server
         * registered to take it (a Moot's door does, so it learns which crew calls) and to no other.
         */
        Optional<String> peerTokenFile();

        @WithDefault("30s")
        String healthCheckInterval();

        @WithDefault("5s")
        String healthCheckTimeout();

        @WithDefault("true")
        boolean requiredForReadiness();
    }

    interface Model {
        @WithDefault("default")
        String name();

        /** The engine type of the static endpoint ({@code ollama}, {@code vllm}, ...); any other type is a plain OpenAI-compatible server. */
        @WithDefault("openai")
        String server();

        // The operator injects the real model via KUBEMOOT_MODEL_MODEL
        // (agent_controller.go) once a model is feasible; an agent created while
        // none is starts without it and uses this default. The sentinel is deliberately NOT a real model name: baking one
        // couples the runtime to a specific model the cluster may not run, and a
        // stale value silently masks a missing config. "unset" resolves for local
        // dev yet fails loudly at inference if a deployment ever forgets to set it.
        @WithDefault("unset")
        String model();

        /** The static endpoint: the base URL of an OpenAI-compatible API (Ollama serves it at {@code /v1}; {@code /v1} is added when missing). */
        @WithDefault("http://localhost:11434")
        String endpoint();

        /**
         * Sampling temperature. Empty (the default) sends none, so the model
         * server applies the model's own published setting; set via
         * KUBEMOOT_MODEL_TEMPERATURE only when the agent overrides it.
         */
        Optional<Double> temperature();

        @WithDefault("4096")
        int maxTokens();

        @WithDefault("10")
        int maxToolIterations();

        /**
         * Whether the model should "think" (emit a reasoning chain) before
         * answering. Maps to ollama's request `think` flag. Empty leaves the
         * model/family default (qwen3 thinks by default). Set false for
         * deterministic tool-calling agents whose latency is dominated by an
         * unneeded reasoning chain; true for reasoning agents (analysts,
         * coordinator). Declared per-agent via KUBEMOOT_MODEL_THINK; the
         * runtime stays generic and only honors the value.
         */
        Optional<Boolean> think();
    }

    /**
     * Triage model configuration — lightweight model for quick "should I contribute?"
     * assessment during discussions. Defaults to same endpoint/model as primary,
     * so without operator overrides the behavior is unchanged.
     */
    interface TriageModel {
        Optional<String> modelId();

        Optional<String> endpoint();

        /** Triage sampling temperature; empty sends none and the model's own setting applies. */
        Optional<Double> temperature();

        @WithDefault("2048")
        int maxTokens();

        /** HTTP timeout for triage inference calls. High default allows agents to queue on
         *  a contended GPU rather than timing out. The GPU is a shared resource — agents
         *  should wait their turn, not fail because others are ahead in the queue. */
        @WithDefault("120")
        int timeoutSeconds();
    }

    interface RagSource {
        String name();
        String endpoint();

        /** The source's MCP endpoint (streamable HTTP), where the search tool is called. Absent: endpoint plus /mcp. */
        Optional<String> mcpEndpoint();

        /** The search tool's name. Absent: the source's name plus _search, the retrieval contract's name. */
        Optional<String> tool();

        @WithDefault("5")
        int topK();

        /** Minimum similarity (0 to 1) a chunk needs; the query service drops lower scores. Absent sends no floor. */
        Optional<Double> threshold();
    }

    interface McpServer {
        String name();
        String endpoint();

        Optional<List<String>> enabledTools();
        Optional<List<String>> disabledTools();
    }
}
