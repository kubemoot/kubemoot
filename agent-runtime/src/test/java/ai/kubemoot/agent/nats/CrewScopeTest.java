package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.config.AgentProperties;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * Pins every namespace-scoped NATS format the agent-runtime builds and parses. The
 * operator, discussion gateway, and dashboard produce and parse the same strings, so
 * a change here is a cross-component protocol change.
 */
class CrewScopeTest {

    private static final CrewScope A = CrewScope.of("team-a", "homelab-pilot");
    private static final CrewScope B = CrewScope.of("team-b", "homelab-pilot");
    private static final CrewScope CREWLESS = CrewScope.of("team-a", null);

    // --- build ---

    @Test
    void discussionSubjects_carryNamespaceThenCrew() {
        assertEquals("kubemoot.discuss.team-a.homelab-pilot.", A.discussPrefix());
        assertEquals("kubemoot.discuss.team-a.homelab-pilot.>", A.discussWildcard());
        assertEquals("kubemoot.discuss.team-a.homelab-pilot.kubernetes.>", A.channelWildcard(" kubernetes "));
        assertEquals("kubemoot.discuss.team-a.homelab-pilot.kubernetes.t1", A.discussSubject("kubernetes", "t1"));
        assertEquals("kubemoot.discuss.team-a.homelab-pilot.broadcast.t1", A.broadcastSubject("t1"));
    }

    @Test
    void requestSubjectAndConsumer() {
        assertEquals("kubemoot.request.team-a.homelab-pilot.q", A.requestSubject());
        assertEquals("request-team-a-homelab-pilot", A.requestConsumer());
    }

    @Test
    void coordinatorLogSubjects_areOnePerThreadAndScopedByNamespaceThenCrew() {
        assertEquals("kubemoot.coordinator.team-a.homelab-pilot.t1", A.coordinatorSubject("t1"));
        assertEquals("kubemoot.coordinator.team-a.homelab-pilot.>", A.coordinatorWildcard());
        assertEquals("kubemoot.coordinator.team-b.homelab-pilot.t1", B.coordinatorSubject("t1"));
        assertEquals("kubemoot.coordinator.team-a.t1", CREWLESS.coordinatorSubject("t1"));
    }

    @Test
    void lifecycleSubjects() {
        assertEquals("kubemoot.lifecycle.team-a.homelab-pilot.waking.k8s-config",
                A.lifecycleSubject("waking", "k8s-config"));
        assertEquals("kubemoot.lifecycle.team-a.homelab-pilot.>", A.lifecycleWildcard());
    }

    @Test
    void artifactSubjectAndKeyPrefix() {
        assertEquals("kubemoot.artifacts.team-a.homelab-pilot.t1", A.artifactSubject("t1"));
        assertEquals("team-a/homelab-pilot/", A.artifactKeyPrefix());
    }

    @Test
    void chatSubject_underscoresAgentHyphens() {
        assertEquals("kubemoot.chat.team-a.k8s_config", A.chatSubject("k8s-config"));
    }

    @Test
    void kvKeys() {
        assertEquals("team-a.homelab-pilot", A.resumesKey());
        assertEquals("team-a.homelab-pilot.", A.memoryPrefix());
        assertEquals("team-a.homelab-pilot.gpu-topology.rig0", A.memoryKey("gpu-topology", "rig0"));
        assertEquals("team-a.homelab-pilot.gpu_topology.a_b", A.memoryKey("gpu topology", "a.b"));
        assertEquals("team-a.k8s-config", A.agentStateKey("k8s-config"));
        assertEquals("latency.team-a.k8s-config.RTX_5090", A.latencyKey("k8s-config", "RTX 5090"));
    }

    @Test
    void sameCrewInTwoNamespaces_producesDistinctSubjectsAndKeys() {
        assertNotEquals(A.discussWildcard(), B.discussWildcard());
        assertNotEquals(A.broadcastSubject("t1"), B.broadcastSubject("t1"));
        assertNotEquals(A.requestSubject(), B.requestSubject());
        assertNotEquals(A.requestConsumer(), B.requestConsumer());
        assertNotEquals(A.lifecycleWildcard(), B.lifecycleWildcard());
        assertNotEquals(A.artifactSubject("t1"), B.artifactSubject("t1"));
        assertNotEquals(A.artifactKeyPrefix(), B.artifactKeyPrefix());
        assertNotEquals(A.chatSubject("x"), B.chatSubject("x"));
        assertNotEquals(A.resumesKey(), B.resumesKey());
        assertNotEquals(A.memoryPrefix(), B.memoryPrefix());
        assertNotEquals(A.agentStateKey("x"), B.agentStateKey("x"));
        assertNotEquals(A.latencyKey("x", "p"), B.latencyKey("x", "p"));
        // Neither namespace's wildcard matches the other's subjects.
        assertFalse(B.broadcastSubject("t1").startsWith(A.discussPrefix()));
    }

    @Test
    void crewless_scopesByNamespaceAlone() {
        assertFalse(CREWLESS.hasCrew());
        assertEquals("kubemoot.discuss.team-a.>", CREWLESS.discussWildcard());
        assertEquals("kubemoot.discuss.team-a.broadcast.t1", CREWLESS.broadcastSubject("t1"));
        assertEquals("kubemoot.lifecycle.team-a.ready.solo", CREWLESS.lifecycleSubject("ready", "solo"));
        assertEquals("kubemoot.artifacts.team-a.nocrew.t1", CREWLESS.artifactSubject("t1"));
        assertEquals("team-a.default.", CREWLESS.memoryPrefix());
    }

    @Test
    void crewless_hasNoRequestQueueOrResumes() {
        assertThrows(IllegalStateException.class, CREWLESS::requestSubject);
        assertThrows(IllegalStateException.class, CREWLESS::requestConsumer);
        assertThrows(IllegalStateException.class, CREWLESS::resumesKey);
    }

    @Test
    void forCrew_keepsNamespace() {
        assertEquals(A, CREWLESS.forCrew("homelab-pilot"));
        assertEquals(CREWLESS, A.forCrew(""));
        assertEquals(CREWLESS, A.forCrew(null));
    }

    // --- validation ---

    @Test
    void blankNamespace_isRejected() {
        assertThrows(IllegalArgumentException.class, () -> CrewScope.of(null, "c"));
        assertThrows(IllegalArgumentException.class, () -> CrewScope.of("  ", "c"));
    }

    @Test
    void multiTokenNamesAreRejected() {
        assertThrows(IllegalArgumentException.class, () -> CrewScope.of("a.b", "c"));
        assertThrows(IllegalArgumentException.class, () -> CrewScope.of("a", "c.d"));
        assertThrows(IllegalArgumentException.class, () -> CrewScope.of("a", "c>"));
        assertThrows(IllegalArgumentException.class, () -> CrewScope.of("a*", "c"));
    }

    // --- parse ---

    @Test
    void channelOf_readsTheTokenAfterNamespaceAndCrew() {
        // parts[2] of this subject is the namespace; the channel is further in.
        assertEquals("kubernetes", A.channelOf("kubemoot.discuss.team-a.homelab-pilot.kubernetes.t1", "general"));
        assertEquals("broadcast", A.channelOf(A.broadcastSubject("t1"), "general"));
        assertEquals("broadcast", CREWLESS.channelOf(CREWLESS.broadcastSubject("t1"), "general"));
    }

    @Test
    void channelOf_fallsBackOutsideScopeOrWhenMalformed() {
        assertEquals("general", A.channelOf(B.broadcastSubject("t1"), "general"));
        assertEquals("general", A.channelOf("kubemoot.discuss.team-a.homelab-pilot.onlychannel", "general"));
        assertEquals("general", A.channelOf(null, "general"));
        assertEquals("general", A.channelOf("kubemoot.request.team-a.homelab-pilot", "general"));
    }

    @Test
    void parseDiscuss_roundTrips() {
        var parsed = CrewScope.parseDiscuss(B.discussSubject("kubernetes", "t-1")).orElseThrow();
        assertEquals(new CrewScope.DiscussSubject("team-b", "homelab-pilot", "kubernetes", "t-1"), parsed);
    }

    @Test
    void parseDiscuss_rejectsForeignOrShortSubjects() {
        assertEquals(Optional.empty(), CrewScope.parseDiscuss("kubemoot.discuss.homelab-pilot.broadcast"));
        assertEquals(Optional.empty(), CrewScope.parseDiscuss("kubemoot.chat.team-a.x"));
        assertEquals(Optional.empty(), CrewScope.parseDiscuss("kubemoot.discuss.a..b.c"));
        assertEquals(Optional.empty(), CrewScope.parseDiscuss(null));
    }

    @Test
    void parseLifecycle_roundTrips() {
        var parsed = CrewScope.parseLifecycle(A.lifecycleSubject("ready", "k8s-config")).orElseThrow();
        assertEquals(new CrewScope.LifecycleSubject("team-a", "homelab-pilot", "ready", "k8s-config"), parsed);
        assertEquals(Optional.empty(), CrewScope.parseLifecycle("kubemoot.lifecycle.homelab-pilot.ready"));
    }

    // --- namespace resolution ---

    @Test
    void resolveNamespace_prefersConfiguredValue(@TempDir Path dir) throws Exception {
        Path file = Files.writeString(dir.resolve("namespace"), "from-file");
        assertEquals("from-env", CrewScope.resolveNamespace(" from-env ", file));
    }

    @Test
    void resolveNamespace_fallsBackToServiceAccountFile(@TempDir Path dir) throws Exception {
        Path file = Files.writeString(dir.resolve("namespace"), "from-file\n");
        assertEquals("from-file", CrewScope.resolveNamespace(null, file));
        assertEquals("from-file", CrewScope.resolveNamespace("  ", file));
    }

    @Test
    void resolveNamespace_failsWhenBothAbsent(@TempDir Path dir) throws Exception {
        Path missing = dir.resolve("missing");
        var e = assertThrows(IllegalStateException.class, () -> CrewScope.resolveNamespace(null, missing));
        assertTrue(e.getMessage().contains("KUBEMOOT_NAMESPACE"));
        Path empty = Files.writeString(dir.resolve("empty"), "  ");
        assertThrows(IllegalStateException.class, () -> CrewScope.resolveNamespace("", empty));
    }

    @Test
    void fromProperties_usesNamespaceAndCrew() {
        var props = mock(AgentProperties.class);
        when(props.namespace()).thenReturn(Optional.of("team-a"));
        when(props.crew()).thenReturn(Optional.of("homelab-pilot"));
        assertEquals(A, CrewScope.fromProperties(props));
    }

    @Test
    void everyAssetIsTheCrewsOwnAndNamedLikeTheOperatorsContract() {
        var s = CrewScope.of("team", "alpha");
        assertEquals("KUBEMOOT_DISCUSS_alpha", s.discussStream());
        assertEquals("KUBEMOOT_COORDINATOR_alpha", s.coordinatorStream());
        assertEquals("KUBEMOOT_REQUEST_alpha", s.requestStream());
        assertEquals("kubemoot_agent_state_alpha", s.stateBucket());
        assertEquals("kubemoot_conversations_alpha", s.conversationsBucket());
        assertEquals("kubemoot_coordinator_leases_alpha", s.leasesBucket());
        assertEquals("kubemoot_latency_alpha", s.latencyBucket());
        assertEquals("kubemoot_crew_memory_alpha", s.memoryBucket());
        assertEquals("kubemoot_crew_resumes_alpha", s.resumesBucket());
        assertEquals("kubemoot_workspace_alpha", s.workspaceBucket());
    }

    @Test
    void sameCrewNameInAnotherNamespaceHasTheSameAssetNamesInItsOwnAccount() {
        assertEquals(CrewScope.of("team", "alpha").memoryBucket(), CrewScope.of("other", "alpha").memoryBucket());
        assertNotEquals(CrewScope.of("team", "alpha").memoryBucket(), CrewScope.of("team", "bravo").memoryBucket());
    }

    @Test
    void aCrewlessAgentOwnsNoAssetAndSaysSo() {
        var s = CrewScope.of("team", null);
        for (java.util.function.Supplier<String> asset : java.util.List.<java.util.function.Supplier<String>>of(
                s::discussStream, s::coordinatorStream, s::requestStream, s::stateBucket, s::conversationsBucket,
                s::leasesBucket, s::latencyBucket, s::memoryBucket, s::resumesBucket, s::workspaceBucket)) {
            var e = assertThrows(IllegalStateException.class, asset::get);
            assertTrue(e.getMessage().contains("has no crew"), e.getMessage());
        }
    }

    @Test
    void conversationKeyCarriesNamespaceAndCrew() {
        assertEquals("conv.ns1.crew-a.c-9", CrewScope.of("ns1", "crew-a").conversationKey("c-9"));
        assertEquals("conv.ns1.default.c-9", CrewScope.of("ns1", null).conversationKey("c-9"));
    }

    @Test
    void personMemoryKeysCarryTheIdAndNeverOverlapAnotherId() {
        var scope = CrewScope.of("ns1", "crew-a");
        assertEquals("ns1.crew-a.u.abc.", scope.personMemoryPrefix("abc"));
        assertEquals("ns1.crew-a.u.abc.prefs.style", scope.personMemoryKey("abc", "prefs", "style"));
        assertFalse(scope.personMemoryPrefix("abcd").startsWith(scope.personMemoryPrefix("abc")));
        assertEquals("ns1.crew-a.u.abc.a_b.c_d", scope.personMemoryKey("abc", "a.b", "c d"),
                "a model's topic and key never add a key part");
    }

    @Test
    void anIdThatCannotBeAKeySegmentHasNoPersonScope() {
        var scope = CrewScope.of("ns1", "crew-a");
        for (String id : new String[] {null, "", "a.b", "a b", "a>b", "a*", "../x", "a".repeat(129)}) {
            assertFalse(CrewScope.validPersonId(id), String.valueOf(id));
            assertThrows(IllegalArgumentException.class, () -> scope.personMemoryPrefix(id));
        }
        assertTrue(CrewScope.validPersonId("a".repeat(128)));
        assertTrue(CrewScope.validPersonId("Ab_=-09"));
    }

    @Test
    void aPersonKeyIsToldFromACrewKeyByItsShape() {
        var scope = CrewScope.of("ns1", "crew-a");
        assertTrue(scope.isPersonMemoryKey("ns1.crew-a.u.abc.prefs.style"));
        assertTrue(scope.isPersonMemoryKey("ns1.crew-a.u.bad!.p.k"), "malformed ids fail closed");
        assertFalse(scope.isPersonMemoryKey("ns1.crew-a.u.style"), "a crew topic named u");
        assertFalse(scope.isPersonMemoryKey("ns1.crew-a.gpu.rig0"));
        assertFalse(scope.isPersonMemoryKey("ns1.other.u.abc.prefs.style"));
        assertFalse(scope.isPersonMemoryKey(null));
    }
}
