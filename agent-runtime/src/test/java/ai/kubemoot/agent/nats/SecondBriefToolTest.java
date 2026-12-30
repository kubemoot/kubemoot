package ai.kubemoot.agent.nats;

import dev.langchain4j.agent.tool.ToolExecutionRequest;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

class SecondBriefToolTest {

    private static final String AGENT = "cluster-shell";

    private final SecondBriefTool tool = new SecondBriefTool(Set.of(AGENT));

    private static ToolExecutionRequest call(String name, String arguments) {
        return ToolExecutionRequest.builder().id("c").name(name).arguments(arguments).build();
    }

    private static String asks(String... entries) {
        return "{\"asks\":[" + String.join(",", entries) + "]}";
    }

    @Test
    void oneAskForEachKnownAgentIsKeptAndTheRestDropped() {
        var taken = tool.take(List.of(call(SecondBriefTool.NAME, asks(
                "{\"agent\":\"" + AGENT + "\",\"task\":\"first\"}",
                "{\"agent\":\"" + AGENT + "\",\"task\":\"second\"}",
                "{\"agent\":\"stranger\",\"task\":\"third\"}"))));

        assertTrue(taken.isEmpty());
        assertEquals(List.of(new SecondBriefState.Ask(AGENT, "first", "", "")), tool.asks());
    }

    @Test
    void aCallThatAsksNothingUsableIsRefused() {
        for (String arguments : new String[] {null, "", "not json", "{}", asks("{\"agent\":\"" + AGENT + "\"}")}) {
            assertTrue(tool.take(List.of(call(SecondBriefTool.NAME, arguments))).isPresent(), arguments);
        }
        assertTrue(tool.take(List.of(call("another", asks("{\"agent\":\"" + AGENT + "\",\"task\":\"t\"}"))))
                .isPresent());
        assertTrue(tool.asks().isEmpty());
    }

    @Test
    void theSchemaNamesWhoCanBeAskedAndRequiresAgentAndTask() {
        var spec = tool.spec();

        assertEquals(SecondBriefTool.NAME, spec.name());
        assertTrue(spec.description().contains(AGENT), spec.description());
        assertEquals(List.of("asks"), spec.parameters().required());
    }

    @Test
    void theBriefTextKeepsEachValueOnOneLine() {
        String text = SecondBriefTool.briefText("why\nso?",
                new SecondBriefState.Ask(AGENT, "look\n\nagain", "zero", "the field"));

        assertTrue(text.contains("\"why so?\"") && text.contains("what to find: look again"), text);
    }
}
