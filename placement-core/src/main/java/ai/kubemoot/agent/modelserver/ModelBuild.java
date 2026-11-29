package ai.kubemoot.agent.modelserver;

import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Which weights a served model is, as the operator publishes it in
 * {@link ServerState#modelBuilds()}: the same on whichever server or accelerator serves
 * them, so evidence about a model is kept by build and not by server. A Hugging Face
 * build is its repository, revision and quantization; an Ollama build is its tag and
 * digest. A field the operator did not publish is empty.
 *
 * @param id           the stable key: {@code hf:<repo>@<revision>} (with {@code #<quantization>}
 *                     when declared) or {@code ollama:<tag>@<digest>}
 * @param repo         the Hugging Face repository
 * @param revision     the commit the weights are pinned to
 * @param quantization how the weights are quantized, as declared or reported (free text)
 * @param tag          the Ollama tag
 * @param digest       the content digest the engine reported
 */
public record ModelBuild(String id, String repo, String revision, String quantization, String tag, String digest) {

    public ModelBuild {
        id = id == null ? "" : id;
        repo = repo == null ? "" : repo;
        revision = revision == null ? "" : revision;
        quantization = quantization == null ? "" : quantization;
        tag = tag == null ? "" : tag;
        digest = digest == null ? "" : digest;
    }

    /** The build as the bus contract describes it ({@code model-build.json}); empty fields are left out. */
    public Map<String, Object> toMap() {
        Map<String, Object> m = new LinkedHashMap<>();
        m.put("id", id);
        putIfSet(m, "repo", repo);
        putIfSet(m, "revision", revision);
        putIfSet(m, "quantization", quantization);
        putIfSet(m, "tag", tag);
        putIfSet(m, "digest", digest);
        return m;
    }

    private static void putIfSet(Map<String, Object> m, String key, String value) {
        if (!value.isEmpty()) {
            m.put(key, value);
        }
    }
}
