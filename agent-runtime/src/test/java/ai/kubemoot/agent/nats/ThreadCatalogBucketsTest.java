package ai.kubemoot.agent.nats;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

import ai.kubemoot.agent.chat.CallHeaders;
import io.nats.client.Connection;
import io.nats.client.ObjectStore;
import io.nats.client.api.ObjectInfo;
import io.nats.client.impl.Headers;
import java.util.List;
import org.junit.jupiter.api.Test;

/** The catalog of a thread reads the crew's own workspace bucket. */
class ThreadCatalogBucketsTest {

    private static final String PREFIX = "ns/crew/t1/";
    private static final String BUCKET = "kubemoot_workspace_crew";

    private static ObjectInfo call(String key) {
        var h = new Headers();
        h.put(CallHeaders.OPERATION_NAME, CallHeaders.OPERATION_EXECUTE_TOOL);
        h.put(CallHeaders.TOOL_NAME, "pods_list");
        h.put(CallHeaders.AGENT_NAME, "k8s");
        h.put(CallHeaders.BYTES, "20");
        var info = mock(ObjectInfo.class);
        when(info.getObjectName()).thenReturn(key);
        when(info.isDeleted()).thenReturn(false);
        when(info.getSize()).thenReturn(20L);
        when(info.getHeaders()).thenReturn(h);
        return info;
    }

    @Test
    void callsAreListedFromTheCrewsWorkspaceInKeyOrder() throws Exception {
        var conn = mock(Connection.class);
        var store = mock(ObjectStore.class);
        when(conn.objectStore(BUCKET)).thenReturn(store);
        var listed = List.of(call(PREFIX + "k8s/002-pods_list"), call(PREFIX + "k8s/001-pods_list"),
                call("ns/crew/t2/k8s/001-pods_list"));
        when(store.getList()).thenReturn(listed);

        var keys = ThreadCatalog.load(conn, BUCKET, PREFIX).entries().stream().map(ThreadCatalog.Entry::key).toList();

        assertEquals(List.of(PREFIX + "k8s/001-pods_list", PREFIX + "k8s/002-pods_list"), keys);
    }

    @Test
    void aWorkspaceTheOperatorHasNotCreatedYetGivesAnEmptyCatalog() throws Exception {
        var conn = mock(Connection.class);
        when(conn.objectStore(BUCKET)).thenThrow(new java.io.IOException("stream not found"));

        assertEquals(0, ThreadCatalog.load(conn, BUCKET, PREFIX).calls());
    }

    @Test
    void aListingThatFailsForAnotherReasonAlsoGivesAnEmptyCatalog() throws Exception {
        var conn = mock(Connection.class);
        var store = mock(ObjectStore.class);
        when(conn.objectStore(BUCKET)).thenReturn(store);
        when(store.getList()).thenThrow(new java.io.IOException("nats down"));

        assertEquals(0, ThreadCatalog.load(conn, BUCKET, PREFIX).calls());
    }
}
