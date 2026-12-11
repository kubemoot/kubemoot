package ai.kubemoot.agent.signal;

import dev.langchain4j.model.chat.request.json.JsonEnumSchema;
import dev.langchain4j.model.chat.request.json.JsonObjectSchema;
import org.junit.jupiter.api.Test;

import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

class SignalToolTest {

    private final SignalTool tool = new SignalTool(SignalTestKinds.consent3());

    @Test
    void theSchemaIsGeneratedFromTheArchetype() {
        var spec = tool.spec();
        assertEquals("signal", spec.name());
        JsonObjectSchema params = spec.parameters();
        var kind = (JsonEnumSchema) params.properties().get("kind");
        assertEquals(List.of("agree", "concern", "question", "stand_aside", "tool_gap", "no_data", "block"),
                kind.enumValues(), "the kinds are the archetype's names, in its order");
        assertTrue(spec.description().contains("- question: ask the agent that made a finding to recheck it"),
                "each kind's meaning is in the description: " + spec.description());
        assertEquals(List.of("kind", "statement"), params.required());
        assertTrue(params.properties().keySet().containsAll(List.of("to", "statement", "reason", "evidence")));
        assertTrue(params.properties().get("to").description().contains("question"),
                "to says which kinds need it");
    }

    @Test
    void anArchetypeWithoutAnAddressedKindOffersNoTo() {
        var plain = new SignalTool(DeclaredSignals.parse("[{\"name\":\"approve\",\"meaning\":\"yes\"}]"));
        var params = plain.spec().parameters();
        assertFalse(params.properties().containsKey("to"));
        assertEquals(List.of("approve"), ((JsonEnumSchema) params.properties().get("kind")).enumValues());
    }

    @Test
    void aValidCallIsTheVerdict() {
        var outcome = tool.accept("""
                {"kind":"concern","statement":"k8s-nodes reported 100 nodes","reason":"the node list has 7",
                 "evidence":"ns/crew/t1/k8s-nodes/001-resources_list"}""");
        assertTrue(outcome.recorded());
        var call = outcome.call();
        assertEquals("concern", call.kind());
        assertEquals(SignalEffect.CONCERN, call.effect());
        assertEquals("", call.to(), "to is kept only for an addressed kind");
        assertEquals("k8s-nodes reported 100 nodes\nReason: the node list has 7\n"
                + "Evidence: ns/crew/t1/k8s-nodes/001-resources_list", call.stated());
        assertTrue(outcome.response().startsWith("{\"recorded\":\"concern\""), outcome.response());
    }

    @Test
    void aConcernNamesTheClaimItDoubtsAndWhatContradictsItInStructuredFields() {
        var props = tool.spec().parameters().properties();
        assertTrue(props.containsKey("doubted") && props.containsKey("contradiction"));
        assertTrue(props.get("doubted").description().contains("doubt"));
        var named = tool.accept("""
                {"kind":"concern","statement":"the node count is wrong","doubted":"the cluster has 100 nodes",
                 "contradiction":"k8s-nodes/001-resources_list lists 7 nodes"}""").call();
        assertEquals("the cluster has 100 nodes", named.doubted());
        assertEquals("k8s-nodes/001-resources_list lists 7 nodes", named.contradiction());
        var bare = tool.accept("{\"kind\":\"concern\",\"statement\":\"the node count looks wrong\"}").call();
        assertTrue(bare.doubted().isEmpty() && bare.contradiction().isEmpty(), "nothing named");
        var onlyDoubted = tool.accept("{\"kind\":\"concern\",\"statement\":\"x\",\"doubted\":\"100 nodes\"}").call();
        assertTrue(onlyDoubted.contradiction().isEmpty(), "a doubt with nothing contradicting it");
        var evidenceOnly = tool.accept("{\"kind\":\"concern\",\"statement\":\"x\",\"evidence\":\"k1\"}").call();
        assertTrue(evidenceOnly.doubted().isEmpty() && evidenceOnly.contradiction().isEmpty(),
                "plain evidence is not a contradiction");
        var malformed = tool.accept("{\"kind\":\"concern\",\"statement\":\"x\",\"doubted\":{\"a\":1}}").call();
        assertTrue(malformed.doubted().isEmpty() || malformed.doubted().startsWith("{"), "a non-text doubt is not text");
    }

    @Test
    void aQuestionNamesTheAgentItIsSaidTo() {
        var outcome = tool.accept("""
                {"kind":"question","to":"k8s-nodes","statement":"can you recheck the node count?",
                 "reason":"100 seems high for this homelab"}""");
        assertTrue(outcome.recorded());
        assertEquals("k8s-nodes", outcome.call().to());
        assertEquals(SignalEffect.QUESTION, outcome.call().effect());
        assertTrue(outcome.response().contains("\"to\":\"k8s-nodes\""), outcome.response());
    }

    @Test
    void anAddressedKindWithoutToIsRefusedSoTheModelCanFixIt() {
        var outcome = tool.accept("{\"kind\":\"question\",\"statement\":\"recheck?\"}");
        assertFalse(outcome.recorded());
        assertNull(outcome.call());
        assertTrue(outcome.response().contains("\"error\""));
        assertTrue(outcome.response().contains("to"));
    }

    @Test
    void anUndeclaredKindOrUnreadableArgumentsAreRefused() {
        var unknown = tool.accept("{\"kind\":\"vote\",\"statement\":\"x\"}");
        assertFalse(unknown.recorded());
        assertTrue(unknown.response().contains("agree, concern, question"), unknown.response());
        assertFalse(tool.accept("not json").recorded());
        assertFalse(tool.accept(null).recorded());
        assertFalse(tool.accept("").recorded());
    }

    @Test
    void aLongArgumentIsCut() {
        var outcome = tool.accept("{\"kind\":\"agree\",\"statement\":\"" + "x".repeat(5000) + "\"}");
        assertEquals(SignalTool.MAX_ARGUMENT_CHARS, outcome.call().statement().length());
    }

    @Test
    void anAddressedConcernMayNameTheAgentItDoubtsAndStaysANoteWithout() {
        var named = new SignalTool(SignalTestKinds.consent3ConcernRecheck());
        var withTo = named.accept("{\"kind\":\"concern\",\"to\":\"k8s-nodes\",\"statement\":\"100 nodes?\"}");
        assertTrue(withTo.recorded());
        assertEquals("k8s-nodes", withTo.call().to());
        var without = named.accept("{\"kind\":\"concern\",\"statement\":\"100 nodes?\"}");
        assertTrue(without.recorded(), "a concern naming no agent is a note on the table");
        assertEquals("", without.call().to());
        var to = named.spec().parameters().properties().get("to").description();
        assertTrue(to.contains("Required for: question."), to);
        assertTrue(to.contains("For concern, name the agent whose claim you doubt"), to);
        assertTrue(named.accept("{\"kind\":\"question\",\"statement\":\"recheck?\"}").response().contains("error"),
                "a question still needs to");
    }

    @Test
    void theConcernsToTextSaysARecheckOnlyWhenTheKindStartsOne() {
        var starts = new SignalTool(SignalTestKinds.consent3ConcernRecheck()).spec().parameters().properties().get("to");
        assertTrue(starts.description().contains("it is asked to recheck it"), starts.description());
        var note = new SignalTool(DeclaredSignals.parse(
                "[{\"name\":\"concern\",\"meaning\":\"x\",\"addressed\":true}]")).spec().parameters().properties().get("to");
        assertFalse(note.description().contains("recheck"), note.description());
        assertTrue(note.description().contains("you may name the agent"), note.description());
    }

    @Test
    void aConcernAndAQuestionMayNameTheDomainsTheyTouch() {
        var params = tool.spec().parameters();
        assertTrue(params.properties().containsKey("domains"));
        String description = params.properties().get("domains").description();
        assertTrue(description.contains("concern") && description.contains("question"), description);
        assertFalse(description.contains("agree"), "only the kinds that raise a doubt name domains");
        assertEquals(List.of("kind", "statement"), params.required(), "domains is optional");

        var concern = tool.accept("""
                {"kind":"concern","statement":"needs host access for the passthrough check",
                 "domains":["proxmox"," PCIe passthrough ","proxmox",""]}""");
        assertEquals(List.of("proxmox", "PCIe passthrough"), concern.call().domains(),
                "stripped, deduplicated, blanks dropped");
        var question = tool.accept("{\"kind\":\"question\",\"to\":\"k8s-nodes\",\"statement\":\"q\","
                + "\"domains\":[\"nodes\"]}");
        assertEquals(List.of("nodes"), question.call().domains());
    }

    @Test
    void otherKindsKeepNoDomainsAndAMalformedListIsIgnored() {
        assertEquals(List.of(), tool.accept("{\"kind\":\"agree\",\"statement\":\"ok\",\"domains\":[\"x\"]}")
                .call().domains());
        assertEquals(List.of(), tool.accept("{\"kind\":\"concern\",\"statement\":\"s\",\"domains\":\"proxmox\"}")
                .call().domains(), "a string is not a list");
        assertEquals(List.of(), tool.accept("{\"kind\":\"concern\",\"statement\":\"s\"}").call().domains());
        var many = tool.accept("{\"kind\":\"concern\",\"statement\":\"s\",\"domains\":"
                + "[\"a1\",\"b2\",\"c3\",\"d4\",\"e5\",\"f6\",\"g7\"]}");
        assertEquals(5, many.call().domains().size(), "at most five domains are kept");
    }

    @Test
    void anArchetypeWithoutAConcernOrQuestionOffersNoDomains() {
        var plain = new SignalTool(DeclaredSignals.parse("[{\"name\":\"approve\",\"meaning\":\"yes\"}]"));
        assertFalse(plain.spec().parameters().properties().containsKey("domains"));
    }
}
