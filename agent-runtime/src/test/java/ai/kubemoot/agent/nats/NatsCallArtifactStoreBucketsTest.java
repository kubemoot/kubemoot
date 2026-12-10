package ai.kubemoot.agent.nats;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

import com.fasterxml.jackson.databind.ObjectMapper;
import io.nats.client.Connection;
import io.nats.client.ObjectStore;
import io.nats.client.ObjectStoreManagement;
import io.nats.client.api.ObjectInfo;
import io.nats.client.api.ObjectMeta;
import java.util.List;
import java.util.Map;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;

/**
 * The call store writes to the crew's own workspace bucket, never creates it, and keeps numbering a
 * thread's calls. Plain JUnit 5 with a mocked connection.
 */
class NatsCallArtifactStoreBucketsTest {

    private static final CrewScope SCOPE = CrewScope.of("ns-a", "homelab-pilot");
    private static final String WS = SCOPE.workspaceBucket();

    private final NatsConnectionProvider provider = mock(NatsConnectionProvider.class);
    private final Connection conn = mock(Connection.class);
    private final NatsCallArtifactStore store = new NatsCallArtifactStore(provider, new ObjectMapper());

    NatsCallArtifactStoreBucketsTest() throws Exception {
        when(provider.scope()).thenReturn(SCOPE);
        when(provider.getConnection()).thenReturn(conn);
        when(conn.objectStoreManagement()).thenReturn(mock(ObjectStoreManagement.class));
    }

    private static ObjectInfo stored(String key) {
        var info = mock(ObjectInfo.class);
        when(info.getObjectName()).thenReturn(key);
        when(info.isDeleted()).thenReturn(false);
        return info;
    }

    @Test
    void aResultIsWrittenToTheWorkspaceBucketAndTheReferenceNamesIt() throws Exception {
        var workspace = mock(ObjectStore.class);
        when(conn.objectStore(WS)).thenReturn(workspace);

        assertTrue(store.put("t1", "k8s", "pods_list", "ns-a/homelab-pilot/t1/k8s/001-pods_list",
                "abc".getBytes(), Map.of()));

        verify(workspace).put(any(ObjectMeta.class), any(java.io.InputStream.class));
        verify(conn, never()).objectStoreManagement();
        var body = ArgumentCaptor.forClass(byte[].class);
        verify(conn).publish(any(String.class), body.capture());
        assertTrue(new String(body.getValue()).contains("\"bucket\":\"kubemoot_workspace_homelab-pilot\""));
    }

    @Test
    void aWorkingIsAnnouncedToo() throws Exception {
        when(conn.objectStore(WS)).thenReturn(mock(ObjectStore.class));
        String key = "ns-a/homelab-pilot/t1/k8s/001-execute_code";

        assertTrue(store.put("t1", "k8s", "execute_code", key + ".call", "print(1)".getBytes(),
                Map.of(ai.kubemoot.agent.chat.CallHeaders.WORKING_OF, key)));

        var body = ArgumentCaptor.forClass(byte[].class);
        verify(conn).publish(any(String.class), body.capture());
        assertTrue(new String(body.getValue()).contains("\"key\":\"" + key + ".call\""),
                "the sandbox's materializer follows the notice, so execute_code inputs can open the program");
    }

    @Test
    void neverCreatesTheBucket_aMissingOneMeansTheCallIsNotStored() throws Exception {
        when(conn.objectStore(WS)).thenThrow(new java.io.IOException("stream not found"));

        assertFalse(store.put("t1", "k8s", "pods_list", "k", "abc".getBytes(), Map.of()));

        verify(conn, never()).objectStoreManagement();
    }

    @Test
    void aCrewlessAgentOwnsNoWorkspaceAndStoresNothing() throws Exception {
        when(provider.scope()).thenReturn(CrewScope.of("ns-a", null));

        assertFalse(store.put("t1", "k8s", "pods_list", "k", "abc".getBytes(), Map.of()));
        verify(conn, never()).objectStore(any(String.class));
    }

    @Test
    void numberingContinuesPastCallsStoredInTheCrewsWorkspace() throws Exception {
        String prefix = DiscussionArtifacts.threadPrefix(SCOPE, "t1") + "k8s/";
        var workspace = mock(ObjectStore.class);
        var listed = List.of(stored(prefix + "004-pods_list"), stored(prefix + "002-pods_list"));
        when(workspace.getList()).thenReturn(listed);
        when(conn.objectStore(WS)).thenReturn(workspace);

        assertEquals(prefix + "005-events_list", store.reserveKey("t1", "k8s", "events_list"));
    }

    @Test
    void numberingStartsAtOneWhenTheBucketDoesNotExistYet() throws Exception {
        when(conn.objectStore(any(String.class))).thenThrow(new java.io.IOException("stream not found"));

        String prefix = DiscussionArtifacts.threadPrefix(SCOPE, "t1") + "k8s/";
        assertEquals(prefix + "001-pods_list", store.reserveKey("t1", "k8s", "pods_list"));
    }

    @Test
    void aFailureListingABucketThatExistsMeansTheCallIsNotStoredNotNumberedFromOne() throws Exception {
        var workspace = mock(ObjectStore.class);
        when(workspace.getList()).thenThrow(new java.io.IOException("permission violation"));
        when(conn.objectStore(WS)).thenReturn(workspace);

        assertNull(store.reserveKey("t1", "k8s", "pods_list"));
    }

    @Test
    void theNumbersAreReadAgainAfterAFailedListing() throws Exception {
        var workspace = mock(ObjectStore.class);
        when(workspace.getList()).thenThrow(new java.io.IOException("nats down"))
                .thenReturn(List.of());
        when(conn.objectStore(WS)).thenReturn(workspace);
        String prefix = DiscussionArtifacts.threadPrefix(SCOPE, "t1") + "k8s/";

        assertNull(store.reserveKey("t1", "k8s", "pods_list"));
        assertEquals(prefix + "001-pods_list", store.reserveKey("t1", "k8s", "pods_list"));
    }

    // --- a recheck re-reads a stored result ---

    private static final String PREFIX = DiscussionArtifacts.threadPrefix(SCOPE, "t1") + "k8s/";
    private static final String RESULT = PREFIX + "001-pods_list";

    private ObjectInfo withHeaders(String key, Map<String, String> values) {
        var info = stored(key);
        var headers = new io.nats.client.impl.Headers();
        values.forEach(headers::put);
        when(info.getHeaders()).thenReturn(headers);
        return info;
    }

    private ObjectStore workspaceWith(Map<String, String> bodies, ObjectInfo... listed) throws Exception {
        var workspace = mock(ObjectStore.class);
        when(workspace.getList()).thenReturn(List.of(listed));
        for (var e : bodies.entrySet()) {
            org.mockito.Mockito.doAnswer(inv -> {
                ((java.io.OutputStream) inv.getArgument(1)).write(e.getValue().getBytes());
                return null;
            }).when(workspace).get(org.mockito.ArgumentMatchers.eq(e.getKey()), any(java.io.OutputStream.class));
        }
        when(conn.objectStore(WS)).thenReturn(workspace);
        return workspace;
    }

    private ObjectInfo working(String resultKey, String tool) {
        return withHeaders(resultKey + ".call", Map.of(ai.kubemoot.agent.chat.CallHeaders.WORKING_OF, resultKey,
                ai.kubemoot.agent.chat.CallHeaders.TOOL_NAME, tool));
    }

    @Test
    void aStoredResultOfTheSameToolAndArgumentsIsReadBack() throws Exception {
        var result = withHeaders(RESULT, Map.of(ai.kubemoot.agent.chat.CallHeaders.ERROR, "false"));
        var workspace = workspaceWith(Map.of(RESULT, "[{\"n\":1}]", RESULT + ".call", "{\"ns\":\"a\"}"),
                working(RESULT, "pods_list"), result);
        when(workspace.getInfo(RESULT)).thenReturn(result);

        var found = store.storedResult("t1", "k8s", "pods_list", "{\"ns\":\"a\"}");

        assertEquals("[{\"n\":1}]", found.orElseThrow());
    }

    @Test
    void noStoredResultForOtherArgumentsAnotherToolOrNoCallAtAll() throws Exception {
        var result = withHeaders(RESULT, Map.of());
        var workspace = workspaceWith(Map.of(RESULT, "[]", RESULT + ".call", "{\"ns\":\"a\"}"),
                working(RESULT, "pods_list"), result);
        when(workspace.getInfo(RESULT)).thenReturn(result);

        assertTrue(store.storedResult("t1", "k8s", "pods_list", "{\"ns\":\"b\"}").isEmpty(), "new arguments");
        assertTrue(store.storedResult("t1", "k8s", "events_list", "{\"ns\":\"a\"}").isEmpty(), "another tool");
        assertTrue(store.storedResult("t1", "other-agent", "pods_list", "{\"ns\":\"a\"}").isEmpty(), "another agent");
        assertTrue(store.storedResult("t1", "k8s", "pods_list", null).isEmpty(), "no arguments given");
    }

    @Test
    void anotherAgentsOrAnotherThreadsStoredResultIsNeverServed() throws Exception {
        String otherAgent = DiscussionArtifacts.threadPrefix(SCOPE, "t1") + "k8s-other/001-pods_list";
        String otherThread = DiscussionArtifacts.threadPrefix(SCOPE, "t2") + "k8s/001-pods_list";
        var a = withHeaders(otherAgent, Map.of());
        var t = withHeaders(otherThread, Map.of());
        var workspace = workspaceWith(Map.of(otherAgent, "secret-a", otherAgent + ".call", "{}",
                otherThread, "secret-t", otherThread + ".call", "{}"),
                working(otherAgent, "pods_list"), a, working(otherThread, "pods_list"), t);
        when(workspace.getInfo(otherAgent)).thenReturn(a);
        when(workspace.getInfo(otherThread)).thenReturn(t);

        assertTrue(store.storedResult("t1", "k8s", "pods_list", "{}").isEmpty(),
                "the same tool and arguments under another agent or thread are not this agent's results");
    }

    @Test
    void anExpiredOrUnreadableBucketIsAMissNotAnError() throws Exception {
        when(conn.objectStore(WS)).thenThrow(new java.io.IOException("stream not found"));

        assertTrue(store.storedResult("t1", "k8s", "pods_list", "{}").isEmpty());

        var workspace = mock(ObjectStore.class);
        when(workspace.getList()).thenThrow(new java.io.IOException("nats down"));
        org.mockito.Mockito.doReturn(workspace).when(conn).objectStore(WS);
        assertTrue(store.storedResult("t1", "k8s", "pods_list", "{}").isEmpty());
    }

    @Test
    void aResultThatExpiredWhileItsWorkingRemainsIsAMiss() throws Exception {
        var workspace = workspaceWith(Map.of(RESULT + ".call", "{}"), working(RESULT, "pods_list"));
        when(workspace.getInfo(RESULT)).thenThrow(new java.io.IOException("object not found"));

        assertTrue(store.storedResult("t1", "k8s", "pods_list", "{}").isEmpty());
    }

    @Test
    void aToolErrorOrACutResultIsNotReadBack() throws Exception {
        for (String header : List.of(ai.kubemoot.agent.chat.CallHeaders.ERROR, ai.kubemoot.agent.chat.CallHeaders.TRUNCATED)) {
            var result = withHeaders(RESULT, Map.of(header, "true"));
            var workspace = workspaceWith(Map.of(RESULT, "x", RESULT + ".call", "{}"),
                    working(RESULT, "pods_list"), result);
            when(workspace.getInfo(RESULT)).thenReturn(result);

            assertTrue(store.storedResult("t1", "k8s", "pods_list", "{}").isEmpty(), header);
        }
    }

    @Test
    void theLatestMatchingCallWins() throws Exception {
        String newer = PREFIX + "002-pods_list";
        var oldResult = withHeaders(RESULT, Map.of());
        var newResult = withHeaders(newer, Map.of());
        var workspace = workspaceWith(Map.of(RESULT, "old", newer, "new", RESULT + ".call", "{}", newer + ".call", "{}"),
                working(RESULT, "pods_list"), oldResult, working(newer, "pods_list"), newResult);
        when(workspace.getInfo(newer)).thenReturn(newResult);

        assertEquals("new", store.storedResult("t1", "k8s", "pods_list", "{}").orElseThrow());
    }
}
