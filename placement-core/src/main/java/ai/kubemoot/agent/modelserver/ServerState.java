package ai.kubemoot.agent.modelserver;

import com.fasterxml.jackson.annotation.JsonIgnoreProperties;

import java.util.List;
import java.util.Map;

/**
 * Mirror of the JSON document the kubemoot operator publishes to the NATS
 * KV bucket {@code kubemoot_server_state}, one entry per ModelServer.
 * Source of truth: {@code operator/internal/controller/modelserver_controller.go}
 * (ServerState struct + ServerStateBucket constant).
 *
 * Read by {@link ServerSelector} on each inference call to compute
 * live VRAM headroom and pick the freest server — JIT GPU scheduling,
 * see {@code kubemoot/docs/scheduler.md} ("JIT GPU Scheduling → Update
 * (2026-05-28): VRAM-headroom tickets") and [[feedback_jit_gpu_scheduling]].
 *
 * <h3>v1 vs v2 fields</h3>
 * {@code maxParallel}, {@code activeCount}, {@code queueDepth},
 * {@code loadedModels} are v1 inputs (saturation-based scoring) and
 * remain on the record for backward compatibility and observability,
 * but are NOT used in v2 selection scoring. v2 uses:
 * <ul>
 *   <li>{@link #totalVramMiB} — total VRAM available on the GPU
 *       (operator probes DCGM or Ollama {@code /api/show})</li>
 *   <li>{@link #loadedModelFootprintsMiB} — VRAM each loaded model
 *       currently consumes (operator probes Ollama {@code /api/ps})</li>
 * </ul>
 * Combined with in-flight ticket footprints (read separately from the
 * {@code kubemoot_server_tickets} bucket via {@link TicketManager}),
 * these give the per-call decision the live picture it needs.
 *
 * <h3>v3 field</h3>
 * {@link #availableModelFootprintsMiB} holds on-disk sizes from
 * {@code /api/tags} for models not currently loaded. The operator populates it
 * for models in {@code DiscoveredCapacity.AvailableModels} that are NOT already
 * in {@code LoadedModelFootprintsMiB}. It is the cold-load footprint proxy when
 * the model has never been loaded into VRAM yet; agents prefer
 * {@link #loadedModelFootprintsMiB} (actual VRAM size) over it. This is the
 * fallback at true cold start so the fit-gate can reject an oversized model
 * before it loads. Null or absent when the operator pre-dates this field
 * (graceful degradation to the old behavior).
 *
 * <h3>Context fields</h3>
 * {@link #contextLength} is the context window, in tokens, a request to a model
 * not loaded yet can expect on this server; {@link #loadedModelContextLengths}
 * holds the context each loaded model runs with (from {@code /api/ps}). The
 * engine cuts a prompt larger than the context without an error, so the
 * selector never places a call whose prompt does not fit ({@link ContextFit}).
 * Zero or absent means unknown, and an unknown context never refuses a call.
 *
 * <h3>Model speeds</h3>
 * {@link #modelSpeeds} holds, per model calibration found to fit, its calibrated
 * load time and prompt and generation speed and the observed speed of solo crew
 * calls since ({@link ModelSpeed}). The learned placement policy plans with it.
 * Absent means unknown.
 *
 * <h3>Model builds</h3>
 * {@link #modelBuilds} says which weights each model is (repository, revision,
 * quantization; or Ollama tag and digest), by served name. Evidence about a model is
 * kept by this build, never by the server or accelerator, which come and go. Absent
 * means unknown.
 *
 * <h3>Engine-reported load</h3>
 * {@link #switchCostMs} is how long the operator last saw each model take to become ready.
 * {@link #requestsRunning}, {@link #requestsWaiting} and {@link #kvCacheUsage} are what an
 * engine that exports its own load reports for the whole server (vLLM does; Ollama does
 * not). Null means the engine did not report it; a reported zero is zero. Placement reads
 * them through {@link EngineFit} for engines that batch requests.
 *
 * {@code @JsonIgnoreProperties(ignoreUnknown=true)} so adding fields on
 * the operator side never breaks deserialisation on the agent side; the
 * inverse case (operator hasn't published a new field yet) is handled by
 * the manual tree-mapping in {@link ServerSelector#fromJson} which
 * supplies defaults for missing keys.
 */
@JsonIgnoreProperties(ignoreUnknown = true)
public record ServerState(
        String name,
        String endpoint,
        int maxParallel,
        int activeCount,
        int queueDepth,
        List<String> loadedModels,
        boolean ready,
        String lastProbedAt,
        long totalVramMiB,
        Map<String, Long> loadedModelFootprintsMiB,
        Map<String, Long> availableModelFootprintsMiB,
        long contextLength,
        Map<String, Long> loadedModelContextLengths,
        Map<String, ModelSpeed> modelSpeeds,
        String engine,
        Map<String, String> modelEndpoints,
        Integer requestsRunning,
        Integer requestsWaiting,
        Double kvCacheUsage,
        Map<String, Long> switchCostMs,
        Map<String, String> modelStates,
        Map<String, ModelBuild> modelBuilds,
        String fixedModel,
        Map<String, ModelServing> modelServing,
        Integer modelSlots
) {
    /** A state read as published: it is not a view for one model ({@link #forModel}). */
    public ServerState(String name, String endpoint, int maxParallel,
                         int activeCount, int queueDepth, List<String> loadedModels,
                         boolean ready, String lastProbedAt, long totalVramMiB,
                         Map<String, Long> loadedModelFootprintsMiB,
                         Map<String, Long> availableModelFootprintsMiB,
                         long contextLength, Map<String, Long> loadedModelContextLengths,
                         Map<String, ModelSpeed> modelSpeeds, String engine,
                         Map<String, String> modelEndpoints, Integer requestsRunning,
                         Integer requestsWaiting, Double kvCacheUsage, Map<String, Long> switchCostMs,
                         Map<String, String> modelStates, Map<String, ModelBuild> modelBuilds,
                         String fixedModel, Map<String, ModelServing> modelServing) {
        this(name, endpoint, maxParallel, activeCount, queueDepth, loadedModels,
                ready, lastProbedAt, totalVramMiB, loadedModelFootprintsMiB,
                availableModelFootprintsMiB, contextLength, loadedModelContextLengths, modelSpeeds, engine,
                modelEndpoints, requestsRunning, requestsWaiting, kvCacheUsage, switchCostMs, modelStates,
                modelBuilds, fixedModel, modelServing, null);
    }

    /** A state of an operator that pre-dates {@link #modelServing}: no model declares its serving. */
    public ServerState(String name, String endpoint, int maxParallel,
                         int activeCount, int queueDepth, List<String> loadedModels,
                         boolean ready, String lastProbedAt, long totalVramMiB,
                         Map<String, Long> loadedModelFootprintsMiB,
                         Map<String, Long> availableModelFootprintsMiB,
                         long contextLength, Map<String, Long> loadedModelContextLengths,
                         Map<String, ModelSpeed> modelSpeeds, String engine,
                         Map<String, String> modelEndpoints, Integer requestsRunning,
                         Integer requestsWaiting, Double kvCacheUsage, Map<String, Long> switchCostMs,
                         Map<String, String> modelStates, Map<String, ModelBuild> modelBuilds,
                         String fixedModel) {
        this(name, endpoint, maxParallel, activeCount, queueDepth, loadedModels,
                ready, lastProbedAt, totalVramMiB, loadedModelFootprintsMiB,
                availableModelFootprintsMiB, contextLength, loadedModelContextLengths, modelSpeeds, engine,
                modelEndpoints, requestsRunning, requestsWaiting, kvCacheUsage, switchCostMs, modelStates,
                modelBuilds, fixedModel, null);
    }

    /**
     * How many sequences the model serves at once on this server, as declared; 0 when
     * nothing declares it (the {@link #maxParallel} the operator published is then the
     * engine's own default, not a declaration).
     */
    public int declaredSlotsFor(String modelName) {
        if (modelName == null || modelServing == null) return 0;
        ModelServing s = modelServing.get(modelName);
        return s == null ? 0 : s.maxConcurrentSequences();
    }

    /**
     * This state read for one model: {@link #modelSlots} is the sequences the model
     * declares it serves at once, when it declares them. Placement asks a driver about
     * capacity through this view, so the slot count an engine that batches requests
     * uses is the model's own declaration, never a guess; a model that declares none
     * leaves {@link #modelSlots} null.
     */
    public ServerState forModel(String modelName) {
        int slots = declaredSlotsFor(modelName);
        if (slots <= 0) return this;
        return new ServerState(name, endpoint, maxParallel, activeCount, queueDepth, loadedModels, ready,
                lastProbedAt, totalVramMiB, loadedModelFootprintsMiB, availableModelFootprintsMiB,
                contextLength, loadedModelContextLengths, modelSpeeds, engine, modelEndpoints,
                requestsRunning, requestsWaiting, kvCacheUsage, switchCostMs, modelStates, modelBuilds,
                fixedModel, modelServing, slots);
    }

    /**
     * A state of a server whose models are swapped as calls need them: it names no fixed
     * model, which is also how an operator that pre-dates {@link #fixedModel} publishes.
     */
    public ServerState(String name, String endpoint, int maxParallel,
                         int activeCount, int queueDepth, List<String> loadedModels,
                         boolean ready, String lastProbedAt, long totalVramMiB,
                         Map<String, Long> loadedModelFootprintsMiB,
                         Map<String, Long> availableModelFootprintsMiB,
                         long contextLength, Map<String, Long> loadedModelContextLengths,
                         Map<String, ModelSpeed> modelSpeeds, String engine,
                         Map<String, String> modelEndpoints, Integer requestsRunning,
                         Integer requestsWaiting, Double kvCacheUsage, Map<String, Long> switchCostMs,
                         Map<String, String> modelStates, Map<String, ModelBuild> modelBuilds) {
        this(name, endpoint, maxParallel, activeCount, queueDepth, loadedModels,
                ready, lastProbedAt, totalVramMiB, loadedModelFootprintsMiB,
                availableModelFootprintsMiB, contextLength, loadedModelContextLengths, modelSpeeds, engine,
                modelEndpoints, requestsRunning, requestsWaiting, kvCacheUsage, switchCostMs, modelStates,
                modelBuilds, null, null, null);
    }

    /**
     * True when the server serves one fixed model (the operator's {@code swappable: false}):
     * no model is ever woken, slept, loaded or unloaded on it, and only that model is offered.
     */
    public boolean isFixed() {
        return fixedModel != null && !fixedModel.isBlank();
    }

    /**
     * A state that publishes no model builds: a server whose operator pre-dates
     * {@link #modelBuilds}, or one whose models nothing declares or reports a build for.
     */
    public ServerState(String name, String endpoint, int maxParallel,
                         int activeCount, int queueDepth, List<String> loadedModels,
                         boolean ready, String lastProbedAt, long totalVramMiB,
                         Map<String, Long> loadedModelFootprintsMiB,
                         Map<String, Long> availableModelFootprintsMiB,
                         long contextLength, Map<String, Long> loadedModelContextLengths,
                         Map<String, ModelSpeed> modelSpeeds, String engine,
                         Map<String, String> modelEndpoints, Integer requestsRunning,
                         Integer requestsWaiting, Double kvCacheUsage, Map<String, Long> switchCostMs,
                         Map<String, String> modelStates) {
        this(name, endpoint, maxParallel, activeCount, queueDepth, loadedModels,
                ready, lastProbedAt, totalVramMiB, loadedModelFootprintsMiB,
                availableModelFootprintsMiB, contextLength, loadedModelContextLengths, modelSpeeds, engine,
                modelEndpoints, requestsRunning, requestsWaiting, kvCacheUsage, switchCostMs, modelStates,
                Map.of());
    }

    /**
     * The build of {@code modelName}: which weights it is, the same on any server. Empty
     * when the operator published none for it.
     */
    public java.util.Optional<ModelBuild> buildOf(String modelName) {
        if (modelName == null || modelBuilds == null) return java.util.Optional.empty();
        return java.util.Optional.ofNullable(modelBuilds.get(modelName));
    }

    /** The state a model is in while the operator is about to put it to sleep. */
    public static final String DRAINING = "draining";

    /**
     * A state that publishes no per-model states: a server whose operator pre-dates
     * {@link #modelStates}, or an engine that reports none.
     */
    public ServerState(String name, String endpoint, int maxParallel,
                         int activeCount, int queueDepth, List<String> loadedModels,
                         boolean ready, String lastProbedAt, long totalVramMiB,
                         Map<String, Long> loadedModelFootprintsMiB,
                         Map<String, Long> availableModelFootprintsMiB,
                         long contextLength, Map<String, Long> loadedModelContextLengths,
                         Map<String, ModelSpeed> modelSpeeds, String engine,
                         Map<String, String> modelEndpoints, Integer requestsRunning,
                         Integer requestsWaiting, Double kvCacheUsage, Map<String, Long> switchCostMs) {
        this(name, endpoint, maxParallel, activeCount, queueDepth, loadedModels,
                ready, lastProbedAt, totalVramMiB, loadedModelFootprintsMiB,
                availableModelFootprintsMiB, contextLength, loadedModelContextLengths, modelSpeeds, engine,
                modelEndpoints, requestsRunning, requestsWaiting, kvCacheUsage, switchCostMs, Map.of());
    }

    /** A state with no observed switch times: every model's wake cost is unknown. */
    public ServerState(String name, String endpoint, int maxParallel,
                         int activeCount, int queueDepth, List<String> loadedModels,
                         boolean ready, String lastProbedAt, long totalVramMiB,
                         Map<String, Long> loadedModelFootprintsMiB,
                         Map<String, Long> availableModelFootprintsMiB,
                         long contextLength, Map<String, Long> loadedModelContextLengths,
                         Map<String, ModelSpeed> modelSpeeds, String engine,
                         Map<String, String> modelEndpoints, Integer requestsRunning,
                         Integer requestsWaiting, Double kvCacheUsage) {
        this(name, endpoint, maxParallel, activeCount, queueDepth, loadedModels,
                ready, lastProbedAt, totalVramMiB, loadedModelFootprintsMiB,
                availableModelFootprintsMiB, contextLength, loadedModelContextLengths, modelSpeeds, engine,
                modelEndpoints, requestsRunning, requestsWaiting, kvCacheUsage, Map.of());
    }

    /**
     * A state with no engine-reported load: a server whose engine exports none
     * (Ollama), or one published before the load fields were.
     */
    public ServerState(String name, String endpoint, int maxParallel,
                         int activeCount, int queueDepth, List<String> loadedModels,
                         boolean ready, String lastProbedAt, long totalVramMiB,
                         Map<String, Long> loadedModelFootprintsMiB,
                         Map<String, Long> availableModelFootprintsMiB,
                         long contextLength, Map<String, Long> loadedModelContextLengths,
                         Map<String, ModelSpeed> modelSpeeds, String engine,
                         Map<String, String> modelEndpoints) {
        this(name, endpoint, maxParallel, activeCount, queueDepth, loadedModels,
                ready, lastProbedAt, totalVramMiB, loadedModelFootprintsMiB,
                availableModelFootprintsMiB, contextLength, loadedModelContextLengths, modelSpeeds, engine,
                modelEndpoints, null, null, null, Map.of());
    }

    /**
     * A state that names no per-model servers: a ModelServer that is one server at
     * {@link #endpoint}, which is every ModelServer but a vLLM one.
     */
    public ServerState(String name, String endpoint, int maxParallel,
                         int activeCount, int queueDepth, List<String> loadedModels,
                         boolean ready, String lastProbedAt, long totalVramMiB,
                         Map<String, Long> loadedModelFootprintsMiB,
                         Map<String, Long> availableModelFootprintsMiB,
                         long contextLength, Map<String, Long> loadedModelContextLengths,
                         Map<String, ModelSpeed> modelSpeeds, String engine) {
        this(name, endpoint, maxParallel, activeCount, queueDepth, loadedModels,
                ready, lastProbedAt, totalVramMiB, loadedModelFootprintsMiB,
                availableModelFootprintsMiB, contextLength, loadedModelContextLengths, modelSpeeds, engine,
                Map.of());
    }

    /**
     * The server a call for {@code modelName} goes to. A ModelServer that runs one vLLM server
     * per model lists them in {@link #modelEndpoints}, and has no endpoint of its
     * own; every other ModelServer serves every model at {@link #endpoint}.
     */
    public String endpointFor(String modelName) {
        if (modelName != null && modelEndpoints != null) {
            String own = modelEndpoints.get(modelName);
            if (own != null && !own.isBlank()) return own;
        }
        return endpoint;
    }

    /**
     * The key observed latency is kept under: the server's endpoint, or its name for a
     * server that has no single endpoint (vLLM), so two such servers never share one.
     */
    public String latencyKey() {
        return endpoint == null || endpoint.isBlank() ? name : endpoint;
    }

    /** A state that names no engine type: an Ollama server published before the type was. */
    public ServerState(String name, String endpoint, int maxParallel,
                         int activeCount, int queueDepth, List<String> loadedModels,
                         boolean ready, String lastProbedAt, long totalVramMiB,
                         Map<String, Long> loadedModelFootprintsMiB,
                         Map<String, Long> availableModelFootprintsMiB,
                         long contextLength, Map<String, Long> loadedModelContextLengths,
                         Map<String, ModelSpeed> modelSpeeds) {
        this(name, endpoint, maxParallel, activeCount, queueDepth, loadedModels,
                ready, lastProbedAt, totalVramMiB, loadedModelFootprintsMiB,
                availableModelFootprintsMiB, contextLength, loadedModelContextLengths, modelSpeeds, "");
    }

    /** How a call reaches this server's model server, by its engine type. */
    public ChatEngine chatEngine() {
        return ChatEngines.forType(engine);
    }

    /**
     * How long the server last took to make {@code modelName} ready (a wake from sleep),
     * in seconds, as the operator observed it; empty when it has not been observed.
     */
    public java.util.Optional<Double> switchSeconds(String modelName) {
        if (modelName == null || switchCostMs == null) return java.util.Optional.empty();
        Long ms = switchCostMs.get(modelName);
        return ms == null || ms <= 0 ? java.util.Optional.empty() : java.util.Optional.of(ms / 1000.0);
    }

    /**
     * Seconds to make {@code modelName} ready here when it is not resident: the switch time
     * the operator last observed, else the load time calibration measured; empty when
     * neither is known. The one place a switch's cost is read, for the prediction of a
     * call and for the guard that weighs a switch.
     */
    public java.util.Optional<Double> loadSeconds(String modelName) {
        return switchSeconds(modelName)
                .or(() -> speedOf(modelName).filter(s -> s.loadMs() > 0).map(s -> s.loadMs() / 1000.0));
    }

    /** How placement judges fit, crowding, and ticket budget on this server, by its engine type. */
    public EngineFit engineFit() {
        return EngineFits.forType(engine);
    }

    /**
     * True when this server needs no accelerator memory found for {@code modelName}
     * and has the model: its engine reserved the memory when its server started.
     */
    public boolean hostsWithoutMemoryBudget(String modelName) {
        return !engineFit().budgetsMemory() && hasModel(modelName);
    }

    /** A state with no model speeds: every model's cost is unknown. */
    public ServerState(String name, String endpoint, int maxParallel,
                         int activeCount, int queueDepth, List<String> loadedModels,
                         boolean ready, String lastProbedAt, long totalVramMiB,
                         Map<String, Long> loadedModelFootprintsMiB,
                         Map<String, Long> availableModelFootprintsMiB,
                         long contextLength, Map<String, Long> loadedModelContextLengths) {
        this(name, endpoint, maxParallel, activeCount, queueDepth, loadedModels,
                ready, lastProbedAt, totalVramMiB, loadedModelFootprintsMiB,
                availableModelFootprintsMiB, contextLength, loadedModelContextLengths, Map.of());
    }

    /** What {@code modelName} costs here; empty when calibration has not measured it. */
    public java.util.Optional<ModelSpeed> speedOf(String modelName) {
        if (modelName == null || modelSpeeds == null) return java.util.Optional.empty();
        return java.util.Optional.ofNullable(modelSpeeds.get(modelName));
    }

    /** A state with no context information: every context is unknown. */
    public ServerState(String name, String endpoint, int maxParallel,
                         int activeCount, int queueDepth, List<String> loadedModels,
                         boolean ready, String lastProbedAt, long totalVramMiB,
                         Map<String, Long> loadedModelFootprintsMiB,
                         Map<String, Long> availableModelFootprintsMiB) {
        this(name, endpoint, maxParallel, activeCount, queueDepth, loadedModels,
                ready, lastProbedAt, totalVramMiB, loadedModelFootprintsMiB,
                availableModelFootprintsMiB, 0L, Map.of());
    }

    /**
     * The context window, in tokens, a request to {@code modelName} gets here: the
     * context the loaded model runs with, else the server's context for a model
     * it has yet to load. Zero when unknown.
     */
    public long contextLengthFor(String modelName) {
        if (modelName != null && loadedModelContextLengths != null) {
            Long loaded = loadedModelContextLengths.get(modelName);
            if (loaded != null && loaded > 0) return loaded;
        }
        return Math.max(contextLength, 0L);
    }

    /**
     * Backward-compat constructor for callers that pre-date the
     * {@code availableModelFootprintsMiB} field (v3). Passes an empty map so
     * existing code compiles without change; tests and production code built
     * before the v3 operator rolled out degrade gracefully to the pre-v3
     * behavior (no cold-start footprint from /api/tags).
     */
    public ServerState(String name, String endpoint, int maxParallel,
                         int activeCount, int queueDepth, List<String> loadedModels,
                         boolean ready, String lastProbedAt, long totalVramMiB,
                         Map<String, Long> loadedModelFootprintsMiB) {
        this(name, endpoint, maxParallel, activeCount, queueDepth, loadedModels,
                ready, lastProbedAt, totalVramMiB, loadedModelFootprintsMiB,
                java.util.Map.of());
    }

    /**
     * v1 capacity ratio used in the saturation-based scorer. Retained for
     * backward compatibility but not consulted by the v2 headroom path —
     * activeCount is hardcoded to 0 in the operator probe (Ollama doesn't
     * expose in-flight count), so this ratio is always 0/maxParallel = 0
     * for every server. v2 uses {@link #headroomMiB} instead.
     */
    public double saturationRatio() {
        int parallel = Math.max(maxParallel, 1);
        return (double) activeCount / parallel;
    }

    /** v1 free-slot check, retained for backward compatibility. v2 uses headroom. */
    public boolean hasFreeSlot() {
        return activeCount < Math.max(maxParallel, 1);
    }

    /**
     * True when the server has the named model already loaded. v2 uses
     * this as a TIEBREAK only (cold-but-free beats warm-but-saturated);
     * v1 treated it as a hard filter.
     */
    public boolean hasModelLoaded(String modelName) {
        if (modelName == null || loadedModels == null || !offers(modelName)) return false;
        return loadedModels.contains(modelName) && !isDraining(modelName);
    }

    /**
     * True while the operator is waiting for the model's running calls to finish before it
     * puts the model to sleep. A draining model takes no new call: placement reads it as not
     * awake, so a call goes to another awake provider of an acceptable model, or waits for
     * the switch and then wakes it. A state the reader does not know is not draining.
     */
    public boolean isDraining(String modelName) {
        return modelName != null && modelStates != null && DRAINING.equals(modelStates.get(modelName));
    }

    /**
     * True when the server has the model loaded or downloaded, so a call can run
     * it there. The operator lists downloaded models that are not loaded in
     * {@link #availableModelFootprintsMiB}, from the engine's own list, and leaves
     * the list out when every downloaded model is loaded. An engine loads only
     * what it has; a server without the model cannot serve the call.
     */
    public boolean hasModel(String modelName) {
        if (modelName == null || !offers(modelName)) return false;
        String name = withTag(modelName);
        if (loadedModels != null && loadedModels.stream().anyMatch(m -> withTag(m).equals(name))) return true;
        return availableModelFootprintsMiB != null
                && availableModelFootprintsMiB.keySet().stream().anyMatch(m -> withTag(m).equals(name));
    }

    /**
     * True when the server offers the model for placement: any model of a server whose models
     * are swapped, only the fixed model of one that serves a fixed model.
     */
    public boolean offers(String modelName) {
        return !isFixed() || (modelName != null && withTag(modelName).equals(withTag(fixedModel)));
    }

    /** The model name with its tag; Ollama lists an untagged name as {@code name:latest}. */
    static String withTag(String model) {
        return model.contains(":") ? model : model + ":latest";
    }

    /**
     * Sum of all loaded models' VRAM footprints on this server, in MiB.
     * Subtracted from {@link #totalVramMiB} to get the budget available
     * for ticket claims. Returns 0 when no footprint data has been
     * published (operator pre-upgrade or no models loaded).
     */
    public long loadedFootprintSumMiB() {
        if (loadedModelFootprintsMiB == null || loadedModelFootprintsMiB.isEmpty()) return 0L;
        long sum = 0L;
        for (Long v : loadedModelFootprintsMiB.values()) {
            if (v != null) sum += v;
        }
        return sum;
    }

    /**
     * VRAM budget available for new ticket claims, in MiB:
     * {@code totalVramMiB − Σ(loadedModelFootprintsMiB)}. Does NOT
     * account for in-flight tickets — callers subtract those separately
     * via {@link TicketManager#activeFootprintFor}, because tickets live
     * in a different bucket and change between probe cycles.
     *
     * Returns 0 when {@code totalVramMiB} is unset (operator pre-upgrade)
     * — selectors treat 0 headroom as "can't claim here, try elsewhere
     * or fall back to static endpoint". Graceful degradation during
     * rollout when not all servers have published the new fields yet.
     */
    public long preTicketHeadroomMiB() {
        if (totalVramMiB <= 0) return 0L;
        long h = totalVramMiB - loadedFootprintSumMiB();
        return Math.max(h, 0L);
    }

    /**
     * Footprint of a specific loaded model on this server in MiB, or 0
     * when not loaded / unknown. Used as the call-footprint estimate when
     * the desired model is already warm here — the most accurate source.
     */
    public long footprintMiBFor(String modelName) {
        if (modelName == null || loadedModelFootprintsMiB == null) return 0L;
        Long v = loadedModelFootprintsMiB.get(modelName);
        return v == null ? 0L : v;
    }

    /**
     * Best available cold-load footprint estimate for a model on this server,
     * in MiB. Resolution order (most accurate first):
     * <ol>
     *   <li>{@link #loadedModelFootprintsMiB} - actual VRAM size from /api/ps.
     *       Available once the model has been loaded at least once.</li>
     *   <li>{@link #availableModelFootprintsMiB} - on-disk size from /api/tags,
     *       converted to MiB. Available even at true cold start (model downloaded
     *       but never loaded). On-disk size is a reasonable upper bound for VRAM;
     *       quant models typically use similar VRAM and disk sizes.</li>
     *   <li>0 - footprint genuinely unknown (model not downloaded on this server,
     *       or operator pre-dates v3 publishing). Callers treat 0 as "unknown".</li>
     * </ol>
     *
     * This is the fix for the JIT cold-start bug verified 2026-06-11:
     * {@code footprintMiBFor} returned 0 at true cold start (nothing loaded yet)
     * so {@code pickMullingChatModel} fell back to the static endpoint with no
     * VRAM check, loading qwen3:32b onto the 4090 (24 GiB) and spilling 20% to
     * CPU. With this method, the cold-load footprint is known from /api/tags
     * and the fit-gate rejects oversized models before they start loading.
     */
    public long coldLoadFootprintMiB(String modelName) {
        // Prefer the observed VRAM size from /api/ps when the model was previously
        // loaded. This is accurate (actual VRAM occupancy) - no inflation.
        long fromLoaded = footprintMiBFor(modelName);
        if (fromLoaded > 0L) return fromLoaded;
        // Fall back to on-disk size from /api/tags as a proxy. On-disk size
        // UNDERESTIMATES the loaded VRAM footprint (weights expand in VRAM and
        // context buffers add on top): observed 2026-06-11, qwen3:32b is ~19.3 GiB
        // on disk vs ~22.3 GiB loaded (~16% larger). Inflate so the cold-load fit
        // gate uses a VRAM-realistic estimate and does not admit a model that
        // would spill. See [[JIT Fit-Gate Degraded Mode Can Spill]].
        if (modelName == null || availableModelFootprintsMiB == null) return 0L;
        Long v = availableModelFootprintsMiB.get(modelName);
        return v == null ? 0L : (long) (v * ON_DISK_TO_VRAM_FACTOR);
    }

    /**
     * Multiplier converting an on-disk model size (from /api/tags) into a
     * VRAM-realistic cold-load footprint estimate. On-disk quantized weights
     * occupy more once loaded (de-padding + context scratch); ~1.2 matches the
     * observed qwen3:32b ratio (~19.3 GiB disk -> ~22.3 GiB VRAM) with a small
     * safety bias. Only applied to the on-disk fallback, never to an observed
     * /api/ps footprint.
     */
    static final double ON_DISK_TO_VRAM_FACTOR = 1.2;
}
