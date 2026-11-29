package ai.kubemoot.agent.modelserver;

import org.junit.jupiter.api.Test;

import java.util.List;

import static org.junit.jupiter.api.Assertions.*;

/** A model build is a plain value: nulls become empty, and only what is set reaches the contract's shape. */
class ModelBuildTest {

    @Test
    void nullFieldsBecomeEmpty() {
        var b = new ModelBuild(null, null, null, null, null, null);

        assertEquals("", b.id());
        assertEquals("", b.repo());
        assertEquals("", b.revision());
        assertEquals("", b.quantization());
        assertEquals("", b.tag());
        assertEquals("", b.digest());
    }

    @Test
    void toMapKeepsTheIdAndLeavesOutWhatIsNotSet() {
        var hf = new ModelBuild("hf:a/b@abc1234#awq", "a/b", "abc1234", "awq", null, null).toMap();
        assertEquals(List.of("id", "repo", "revision", "quantization"), List.copyOf(hf.keySet()));

        var ollama = new ModelBuild("ollama:m:8b@", null, null, null, "m:8b", null).toMap();
        assertEquals(List.of("id", "tag"), List.copyOf(ollama.keySet()), "no digest reported: none is published");
    }

    @Test
    void anEmptyBuildStillHasItsIdKey() {
        assertEquals(List.of("id"), List.copyOf(new ModelBuild(null, null, null, null, null, null).toMap().keySet()));
    }
}
