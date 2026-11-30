package ai.kubemoot.agent.modelserver;

/**
 * How a model is served, as the operator publishes it in {@link ServerState#modelServing()}
 * ({@code model-serving.json}): the sequences it serves at once, its key-value cache
 * precision, and how its weights are quantized. A field nothing declares is zero or empty.
 *
 * @param maxConcurrentSequences how many sequences the model serves at once: its slot
 *                               count on the server; 0 when not declared
 * @param kvCachePrecision       auto, fp16, bf16 or fp8; empty when not declared
 * @param quantizationMethod     awq, gptq, fp8, int4, int8, gguf or none; empty when not declared
 * @param quantizationBits       the bits per weight; 0 when the method does not fix it
 */
public record ModelServing(int maxConcurrentSequences, String kvCachePrecision, String quantizationMethod,
                           int quantizationBits) {

    public ModelServing {
        maxConcurrentSequences = Math.max(maxConcurrentSequences, 0);
        kvCachePrecision = kvCachePrecision == null ? "" : kvCachePrecision;
        quantizationMethod = quantizationMethod == null ? "" : quantizationMethod;
        quantizationBits = Math.max(quantizationBits, 0);
    }
}
