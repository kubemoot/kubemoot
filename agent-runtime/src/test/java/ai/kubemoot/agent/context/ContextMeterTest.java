package ai.kubemoot.agent.context;

import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.model.chat.request.json.JsonObjectSchema;
import org.junit.jupiter.api.Test;

import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

class ContextMeterTest {

    private static ToolSpecification tool(String name, String description) {
        return ToolSpecification.builder().name(name).description(description)
                .parameters(JsonObjectSchema.builder().addStringProperty("q", "the query").required("q").build()).build();
    }

    @Test
    void nothingIsReportedUntilThePromptAndTheToolsAreMeasured() {
        var meter = new ContextMeter();
        assertTrue(meter.snapshot().isEmpty());
        meter.promptRendered("ASSERT x");
        assertTrue(meter.snapshot().isEmpty(), "tools are not measured yet");
        meter.toolsOffered(List.of());
        assertTrue(meter.snapshot().isPresent());
    }

    @Test
    void thePromptSizeIsTheLengthOfTheRenderedText() {
        var meter = new ContextMeter();
        meter.toolsOffered(List.of());
        meter.promptRendered("ASSERT one\nNEVER two");
        assertEquals(20, meter.snapshot().orElseThrow().promptChars());
        meter.promptRendered("changed");
        assertEquals(7, meter.snapshot().orElseThrow().promptChars());
        meter.promptRendered(null);
        assertEquals(0, meter.snapshot().orElseThrow().promptChars(), "an empty prompt is measured, not unknown");
    }

    @Test
    void theToolSizeIsTheSerializedDefinitionsAndTheirCount() {
        var meter = new ContextMeter();
        meter.promptRendered("p");
        var spec = tool("search", "Find things");
        meter.toolsOffered(List.of(spec));
        String json = "{\"name\":\"search\",\"description\":\"Find things\",\"parameters\":"
                + "{\"type\":\"object\",\"properties\":{\"q\":{\"type\":\"string\",\"description\":\"the query\"}},\"required\":[\"q\"]}}";
        var s = meter.snapshot().orElseThrow();
        assertEquals(json.length(), s.toolChars(), "the definition as JSON");
        assertEquals(1, s.tools());

        meter.toolsOffered(List.of(spec, tool("list", "List things")));
        assertEquals(2, meter.snapshot().orElseThrow().tools());
        assertTrue(meter.snapshot().orElseThrow().toolChars() > s.toolChars());
    }

    @Test
    void aToolWithoutParametersIsMeasured() {
        var meter = new ContextMeter();
        meter.promptRendered("p");
        meter.toolsOffered(List.of(ToolSpecification.builder().name("ping").description("Ping").build()));
        assertEquals("{\"name\":\"ping\",\"description\":\"Ping\"}".length(), meter.snapshot().orElseThrow().toolChars());
    }

    @Test
    void tokensAreServerCountsWithALastAndARunningMean() {
        var meter = new ContextMeter();
        meter.promptRendered("p");
        meter.toolsOffered(List.of());
        meter.promptTokens("qwen", 100);
        meter.promptTokens("qwen", 200);
        meter.promptTokens("qwen", 301);
        var m = meter.snapshot().orElseThrow().models().get(0);
        assertEquals("qwen", m.name());
        assertEquals(301, m.lastPromptTokens());
        assertEquals(200, m.avgPromptTokens(), "mean of 100, 200, 301 is 200.33, rounded");
        assertEquals(3, m.samples());
    }

    @Test
    void theMeanCoversOnlyTheLatestCalls() {
        var meter = new ContextMeter();
        meter.promptRendered("p");
        meter.toolsOffered(List.of());
        for (int i = 0; i < ContextMeter.WINDOW; i++) {
            meter.promptTokens("qwen", 1000);
        }
        for (int i = 0; i < ContextMeter.WINDOW; i++) {
            meter.promptTokens("qwen", 2000);
        }
        var m = meter.snapshot().orElseThrow().models().get(0);
        assertEquals(2000, m.avgPromptTokens(), "the 1000s have left the window");
        assertEquals(ContextMeter.WINDOW, m.samples());
    }

    @Test
    void aCallWithoutUsageAddsNothing() {
        var meter = new ContextMeter();
        meter.promptRendered("p");
        meter.toolsOffered(List.of());
        meter.promptTokens("qwen", null);
        meter.promptTokens("qwen", 0);
        meter.promptTokens("qwen", -3);
        meter.promptTokens("", 50);
        meter.promptTokens(null, 50);
        assertTrue(meter.snapshot().orElseThrow().models().isEmpty());
    }

    @Test
    void eachModelHasItsOwnFigures() {
        var meter = new ContextMeter();
        meter.promptRendered("p");
        meter.toolsOffered(List.of());
        meter.promptTokens("a", 10);
        meter.promptTokens("b", 30);
        meter.promptTokens("a", 20);
        var models = meter.snapshot().orElseThrow().models();
        assertEquals(2, models.size());
        var a = models.stream().filter(m -> m.name().equals("a")).findFirst().orElseThrow();
        assertEquals(15, a.avgPromptTokens());
        assertEquals(20, a.lastPromptTokens());
    }

    @Test
    void modelsAreBounded() {
        var meter = new ContextMeter();
        meter.promptRendered("p");
        meter.toolsOffered(List.of());
        for (int i = 0; i < ContextMeter.MAX_MODELS + 5; i++) {
            meter.promptTokens("m" + i, 10);
        }
        var models = meter.snapshot().orElseThrow().models();
        assertEquals(ContextMeter.MAX_MODELS, models.size());
        assertTrue(models.stream().noneMatch(m -> m.name().equals("m0")), "the model used longest ago is dropped");
    }
}
