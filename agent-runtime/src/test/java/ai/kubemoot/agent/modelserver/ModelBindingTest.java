package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.config.AgentProperties;
import com.fasterxml.jackson.databind.ObjectMapper;
import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.response.ChatResponse;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.attribute.FileTime;
import java.util.List;
import java.util.Optional;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/**
 * The model choice is read when a call needs it: what the operator last wrote to the binding file
 * wins, and the configured value (an env var of an older pod, or a local run) is used where the
 * file says nothing. No restart is needed for a server joining or leaving to reach the fallback.
 */
class ModelBindingTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String ENDPOINT_14 = "http://vllm-rig1:8000";
    private static final String ENDPOINT_32 = "http://vllm-rig0:8000";
    private static final String CONFIGURED_MODEL = "configured-model";
    private static final String CONFIGURED_ENDPOINT = "http://configured:11434";

    @TempDir
    Path dir;
    private Path file;
    private long tick;

    @BeforeEach
    void pointAtAFile() {
        file = dir.resolve(ModelBinding.FILE_NAME);
        System.setProperty(ModelBinding.FILE_PROPERTY, file.toString());
        ModelBinding.reset();
    }

    @AfterEach
    void forget() {
        System.clearProperty(ModelBinding.FILE_PROPERTY);
        ModelBinding.reset();
    }

    private void publish(String json) throws IOException {
        Files.writeString(file, json);
        // a rewrite in the same millisecond must still look like a change, as a swapped ConfigMap does
        Files.setLastModifiedTime(file, FileTime.fromMillis(1_000_000L + (++tick) * 1_000L));
    }

    private static AgentProperties properties() {
        var props = mock(AgentProperties.class);
        var model = mock(AgentProperties.Model.class);
        var triage = mock(AgentProperties.TriageModel.class);
        when(model.model()).thenReturn(CONFIGURED_MODEL);
        when(model.endpoint()).thenReturn(CONFIGURED_ENDPOINT);
        when(model.server()).thenReturn("openai");
        when(model.maxTokens()).thenReturn(512);
        when(triage.modelId()).thenReturn(Optional.empty());
        when(triage.endpoint()).thenReturn(Optional.empty());
        when(props.model()).thenReturn(model);
        when(props.triageModel()).thenReturn(triage);
        return props;
    }

    @Test
    void withNoFileTheConfiguredValuesApply() {
        var props = properties();
        assertEquals(CONFIGURED_MODEL, ModelBinding.modelName(props.model().model()));
        assertEquals(CONFIGURED_ENDPOINT, ModelBinding.staticEndpoint(props));
        assertEquals("openai", ModelBinding.engineType(props));
        assertTrue(ModelBinding.triageEndpoint(props).isEmpty());
        assertTrue(ModelBinding.values().isEmpty());
    }

    @Test
    void theFileWinsAndAnEntryItLacksFallsBackToTheConfiguredValue() throws IOException {
        publish("{\"KUBEMOOT_MODEL_MODEL\":\"qwen3:14b\",\"KUBEMOOT_MODEL_ENDPOINT\":\"" + ENDPOINT_14
                + "\",\"KUBEMOOT_MODEL_SERVER\":\"vllm\",\"KUBEMOOT_TRIAGE_MODEL_MODEL_ID\":\"small\"}");
        var props = properties();

        assertEquals("qwen3:14b", ModelBinding.modelName(props.model().model()));
        assertEquals(ENDPOINT_14, ModelBinding.staticEndpoint(props));
        assertEquals("vllm", ModelBinding.engineType(props));
        assertEquals(Optional.of("small"), ModelBinding.triageModelId(props));
        assertTrue(ModelBinding.triageEndpoint(props).isEmpty(), "the file says nothing of it");
    }

    // The scenario of the smoke run: rig0's server comes up and the operator rewrites the binding.
    // The same process, with no restart, calls the new model and endpoint on its next request.
    @Test
    void aServerJoiningChangesTheNextCallWithNoRestart() throws IOException {
        var props = properties();
        publish("{\"KUBEMOOT_MODEL_MODEL\":\"qwen3:14b\",\"KUBEMOOT_MODEL_ENDPOINT\":\"" + ENDPOINT_14 + "\"}");
        assertEquals(ENDPOINT_14, ModelBinding.staticEndpoint(props));

        publish("{\"KUBEMOOT_MODEL_MODEL\":\"qwen3:32b\",\"KUBEMOOT_MODEL_ENDPOINT\":\"" + ENDPOINT_32 + "\"}");

        assertEquals("qwen3:32b", ModelBinding.modelName(props.model().model()));
        assertEquals(ENDPOINT_32, ModelBinding.staticEndpoint(props));
    }

    @Test
    void aFileThatCannotBeReadKeepsTheLastGoodBindingAndSoDoesAFileThatIsBrieflyAbsent() throws IOException {
        var props = properties();
        publish("{\"KUBEMOOT_MODEL_MODEL\":\"qwen3:14b\",\"KUBEMOOT_MODEL_ENDPOINT\":\"" + ENDPOINT_14 + "\"}");
        assertEquals("qwen3:14b", ModelBinding.modelName(props.model().model()));

        publish("{not json");
        assertEquals("qwen3:14b", ModelBinding.modelName(props.model().model()));

        publish("{\"KUBEMOOT_MODEL_MODEL\":\"qwen3:32b\",\"KUBEMOOT_MODEL_ENDPOINT\":\"" + ENDPOINT_32 + "\"}");
        assertEquals("qwen3:32b", ModelBinding.modelName(props.model().model()));

        Files.delete(file);
        assertEquals("qwen3:32b", ModelBinding.modelName(props.model().model()), "a swapped ConfigMap is briefly absent: keep the last");
    }

    // A bad file is judged once for its identity (modified time and size): the last good binding keeps
    // serving, and the file is not parsed (and reported) again at every call until it changes.
    @Test
    void aMalformedFileIsJudgedOncePerIdentityAndTheLastGoodBindingKeepsServing() throws IOException {
        var props = properties();
        publish("{\"KUBEMOOT_MODEL_MODEL\":\"qwen3:14b\",\"KUBEMOOT_MODEL_ENDPOINT\":\"" + ENDPOINT_14 + "\"}");
        assertEquals(ENDPOINT_14, ModelBinding.staticEndpoint(props));
        int before = ModelBinding.reads;

        publish("{not json");
        for (int i = 0; i < 5; i++) {
            assertEquals("qwen3:14b", ModelBinding.modelName(props.model().model()));
        }
        assertEquals(before + 1, ModelBinding.reads, "parsed once for this identity");

        publish("{\"KUBEMOOT_MODEL_MODEL\":\"qwen3:32b\",\"KUBEMOOT_MODEL_ENDPOINT\":\"" + ENDPOINT_32 + "\"}");
        assertEquals("qwen3:32b", ModelBinding.modelName(props.model().model()), "a good file after a bad one is read");
    }

    // The model and its endpoint are one unit; a model with no endpoint gives a call nowhere to go.
    @Test
    void aBindingWithAModelButNoEndpointIsIgnoredAndTheLastGoodOneServes() throws IOException {
        var props = properties();
        publish("{\"KUBEMOOT_MODEL_MODEL\":\"qwen3:14b\",\"KUBEMOOT_MODEL_ENDPOINT\":\"" + ENDPOINT_14 + "\"}");
        assertEquals(ENDPOINT_14, ModelBinding.choice(props).endpoint());
        publish("{\"KUBEMOOT_MODEL_MODEL\":\"qwen3:32b\"}");

        var choice = ModelBinding.choice(props);
        int before = ModelBinding.reads;
        ModelBinding.choice(props);

        assertEquals(Optional.of("qwen3:14b"), choice.model());
        assertEquals(ENDPOINT_14, choice.endpoint(), "the pair comes from the last good binding together");
        assertEquals(before, ModelBinding.reads, "already judged");
    }

    @Test
    void aBindingWithAModelButNoEndpointAndNoEarlierBindingFallsBackToTheConfiguredPair() throws IOException {
        publish("{\"KUBEMOOT_MODEL_MODEL\":\"qwen3:32b\"}");
        var choice = ModelBinding.choice(properties());
        assertEquals(Optional.empty(), choice.model(), "no bound model: the configured one applies");
        assertEquals(CONFIGURED_ENDPOINT, choice.endpoint());
    }

    @Test
    void blankAndNonTextValuesAreIgnoredAndWeightsParse() throws IOException {
        publish("{\"KUBEMOOT_MODEL_MODEL\":\" \",\"KUBEMOOT_MODEL_ENDPOINT\":3,"
                + "\"KUBEMOOT_MODEL_PREFER_FASTER_TRIAGE\":\"60\",\"KUBEMOOT_MODEL_PREFER_FASTER_MULLING\":\"fast\"}");
        var props = properties();

        assertEquals(CONFIGURED_MODEL, ModelBinding.modelName(props.model().model()));
        assertEquals(CONFIGURED_ENDPOINT, ModelBinding.staticEndpoint(props));
        assertEquals(60L, ModelBinding.weightOr(ModelBinding.PREFER_FASTER_TRIAGE, 5L));
        assertEquals(7L, ModelBinding.weightOr(ModelBinding.PREFER_FASTER_MULLING, 7L), "not a number: configured");
        assertEquals(9L, ModelBinding.weightOr("KUBEMOOT_NOT_THERE", 9L));
    }

    // The fallback chat model asks the binding on every request, so it speaks to whatever server the
    // operator bound last.
    @Test
    void theStaticChatModelCallsWhateverIsBoundNow() {
        var first = mock(ChatModel.class);
        var second = mock(ChatModel.class);
        var bound = new AtomicReference<>(first);
        var live = new StaticChatModel.Live(bound::get);
        var request = mock(ChatRequest.class);
        var answer = mock(ChatResponse.class);
        when(first.chat(request)).thenReturn(answer);
        when(second.chat(request)).thenReturn(answer);

        live.chat(request);
        bound.set(second);
        live.chat(request);
        live.doChat(request);

        verify(first).chat(request);
        verify(second, org.mockito.Mockito.times(2)).chat(request);
    }

    // A model the operator bound that its server no longer serves is the server's error to the
    // caller: the fallback does not quietly answer with some other model.
    @Test
    void aBoundModelThatNoLongerExistsFailsClearlyInsteadOfFallingBack() {
        var gone = mock(ChatModel.class);
        var request = mock(ChatRequest.class);
        when(gone.chat(request)).thenThrow(new IllegalStateException("model 'qwen3:14b' not found on http://vllm-rig1:8000"));
        var live = new StaticChatModel.Live(() -> gone);

        var thrown = org.junit.jupiter.api.Assertions.assertThrows(IllegalStateException.class, () -> live.chat(request));

        assertTrue(thrown.getMessage().contains("qwen3:14b"), thrown.getMessage());
    }

    // The candidate lists and preferFaster weights follow the binding too, so the ranking of a call
    // sees the servers that exist now.
    @Test
    void theCandidateRankingFollowsTheBinding() throws IOException {
        var policy = new CandidatePolicy(MAPPER, null, () -> CandidatePolicy.published(
                new CandidatePolicy.Rules(Optional.empty(), Optional.empty(), 10, 0, 0)),
                new QualityBlend.Settings(10, 0.0), () -> 1.0);
        assertEquals(List.of(), policy.mullingRanking("a", m -> 0L).alternatives(), "no candidates yet");

        publish("{\"KUBEMOOT_MODEL_CANDIDATES_MULLING\":\"[{\\\"model\\\":\\\"a\\\",\\\"score\\\":50},"
                + "{\\\"model\\\":\\\"b\\\",\\\"score\\\":48}]\"}");
        assertEquals(List.of("b"), policy.mullingRanking("a", m -> 0L).alternatives());

        publish("{\"KUBEMOOT_MODEL_CANDIDATES_MULLING\":\"[{\\\"model\\\":\\\"a\\\",\\\"score\\\":50},"
                + "{\\\"model\\\":\\\"c\\\",\\\"score\\\":49},{\\\"model\\\":\\\"b\\\",\\\"score\\\":48}]\"}");
        assertEquals(List.of("c", "b"), policy.mullingRanking("a", m -> 0L).alternatives());
    }
}
