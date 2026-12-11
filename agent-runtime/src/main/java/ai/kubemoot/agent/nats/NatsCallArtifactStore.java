package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.chat.CallArtifactStore;
import ai.kubemoot.agent.chat.CallHeaders;
import ai.kubemoot.agent.chat.CallManifest;
import ai.kubemoot.agent.chat.HeaderValue;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.nats.client.Connection;
import io.nats.client.api.ObjectMeta;
import io.nats.client.impl.Headers;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.inject.Inject;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.nio.charset.StandardCharsets;
import java.time.Instant;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.Optional;
import java.util.Collections;
import java.util.concurrent.atomic.AtomicInteger;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * Writes an agent's tool calls to the discussion workspace, one NATS object for each call's result and
 * one for its working (its arguments, under the result's key with {@code .call}), in the
 * crew's own workspace bucket ({@link CrewScope#workspaceBucket()}) under the thread's key prefix. Objects carry the call's
 * description as NATS object headers, so they expire with the bucket's TTL and are deleted with the
 * thread's other objects by prefix ({@link DiscussionArtifacts#deleteThreadArtifacts}). Each object
 * is also announced on the artifact subject so a sandbox's materializer gets the file.
 */
@ApplicationScoped
public class NatsCallArtifactStore implements CallArtifactStore {

    private static final Logger log = LoggerFactory.getLogger(NatsCallArtifactStore.class);

    /** Call counters kept at once; the least recently used is dropped past this and found again from the store. */
    private static final int MAX_COUNTERS = 500;

    private final NatsConnectionProvider natsProvider;
    private final ObjectMapper mapper;
    /** The last call number given per {@code {thread prefix}{agent}/}, least recently used first out. */
    private final Map<String, AtomicInteger> counters = Collections.synchronizedMap(
            new LinkedHashMap<String, AtomicInteger>(16, 0.75f, true) {
                @Override
                protected boolean removeEldestEntry(Map.Entry<String, AtomicInteger> eldest) {
                    return size() > MAX_COUNTERS;
                }
            });

    @Inject
    public NatsCallArtifactStore(NatsConnectionProvider natsProvider, ObjectMapper mapper) {
        this.natsProvider = natsProvider;
        this.mapper = mapper;
    }

    @Override
    public String threadPrefix(String threadId) {
        return DiscussionArtifacts.threadPrefix(natsProvider.scope(), threadId);
    }

    @Override
    public String reserveKey(String threadId, String agent, String tool) {
        CrewScope scope = natsProvider.scope();
        String agentPrefix = DiscussionArtifacts.threadPrefix(scope, threadId) + agent + "/";
        AtomicInteger counter;
        synchronized (counters) {
            counter = counters.get(agentPrefix);
            if (counter == null) {
                int highest = highestCallNumber(agentPrefix);
                if (highest < 0) {
                    return null;
                }
                counter = new AtomicInteger(highest);
                counters.put(agentPrefix, counter);
            }
        }
        return DiscussionArtifacts.callKey(scope, threadId, agent, counter.incrementAndGet(), tool);
    }

    /**
     * The highest call number already stored under {@code agentPrefix}, so numbering carries on after a
     * restart or after the counter was evicted instead of overwriting an earlier call. Zero when
     * nothing is stored or no connection exists yet; negative when a bucket that exists cannot be
     * listed, because numbering from 1 could overwrite an earlier call, so the call is not stored.
     */
    private int highestCallNumber(String agentPrefix) {
        try {
            Connection conn = natsProvider.getConnection();
            if (conn == null) {
                return 0;
            }
            return highestIn(conn, natsProvider.scope().workspaceBucket(), agentPrefix);
        } catch (Exception e) {
            log.warn("Could not list stored calls under {} ({}): {} - this call is not stored",
                    agentPrefix, e.getClass().getSimpleName(), LogContent.reason(e));
            return -1;
        }
    }

    /** The highest call number under {@code agentPrefix} in one bucket; zero when that bucket does not exist. */
    private static int highestIn(Connection conn, String bucket, String agentPrefix) throws Exception {
        int highest = 0;
        try {
            for (var info : conn.objectStore(bucket).getList()) {
                if (!info.isDeleted() && info.getObjectName().startsWith(agentPrefix)) {
                    highest = Math.max(highest, DiscussionArtifacts.callNumberOf(info.getObjectName(), agentPrefix));
                }
            }
        } catch (Exception e) {
            if (!DiscussionArtifacts.isBucketMissing(e)) {
                throw e;
            }
        }
        return highest;
    }

    @Override
    public boolean put(String threadId, String agent, String tool, String key, byte[] body,
                       Map<String, String> headers) {
        try {
            Connection conn = natsProvider.getConnection();
            if (conn == null) {
                return false;
            }
            String bucket = natsProvider.scope().workspaceBucket();
            String part = headers.containsKey(CallHeaders.WORKING_OF) ? "call" : "result";
            var meta = ObjectMeta.builder(key).description(tool + " " + part).headers(natsHeaders(headers)).build();
            conn.objectStore(bucket).put(meta, new ByteArrayInputStream(body));
            // A working is announced like a result: the materializer follows the notice to put the
            // object where execute_code inputs read it.
            conn.publish(natsProvider.scope().artifactSubject(threadId),
                    mapper.writeValueAsBytes(Map.of("artifact", reference(bucket, agent, tool, key, body.length, headers))));
            log.info("Stored {} call {} ({} bytes) as workspace artifact {}", tool, part, body.length, key);
            return true;
        } catch (Exception e) {
            log.warn("Workspace artifact write failed for {} ({}): {} - the contribution carries the output",
                    key, e.getClass().getSimpleName(), LogContent.reason(e));
            return false;
        }
    }

    @Override
    public Optional<String> storedResult(String threadId, String agent, String tool, String arguments) {
        try {
            Connection conn = natsProvider.getConnection();
            if (conn == null) {
                return Optional.empty();
            }
            var store = conn.objectStore(natsProvider.scope().workspaceBucket());
            String agentPrefix = DiscussionArtifacts.threadPrefix(natsProvider.scope(), threadId) + agent + "/";
            String resultKey = latestWorkingMatch(store, agentPrefix, tool, arguments == null ? "" : arguments);
            return resultKey == null ? Optional.empty() : readResult(store, resultKey);
        } catch (Exception e) {
            // An expired or unreadable store is a miss: the tool runs, as it did before the result was stored.
            log.info("No stored result of {} for the recheck ({}): {}", tool, e.getClass().getSimpleName(),
                    LogContent.reason(e));
            return Optional.empty();
        }
    }

    /** The result key of the latest call under {@code agentPrefix} to {@code tool} whose stored working equals {@code arguments}. */
    private static String latestWorkingMatch(io.nats.client.ObjectStore store, String agentPrefix, String tool,
                                             String arguments) throws Exception {
        String found = null;
        int latest = -1;
        for (var info : store.getList()) {
            String name = info.getObjectName();
            if (info.isDeleted() || !name.startsWith(agentPrefix) || !name.endsWith(CallManifest.WORKING_SUFFIX)) {
                continue;
            }
            String resultKey = header(info, CallHeaders.WORKING_OF);
            int number = DiscussionArtifacts.callNumberOf(name, agentPrefix);
            boolean sameTool = tool.equals(header(info, CallHeaders.TOOL_NAME));
            if (sameTool && resultKey != null && number > latest && arguments.equals(read(store, name))) {
                found = resultKey;
                latest = number;
            }
        }
        return found;
    }

    /** The stored result at {@code key}, unless it was a tool error or was cut at the size cap (then the tool runs again). */
    private static Optional<String> readResult(io.nats.client.ObjectStore store, String key) throws Exception {
        var info = store.getInfo(key);
        if (info == null || info.isDeleted() || "true".equals(header(info, CallHeaders.ERROR))
                || "true".equals(header(info, CallHeaders.TRUNCATED))) {
            return Optional.empty();
        }
        return Optional.of(read(store, key));
    }

    private static String header(io.nats.client.api.ObjectInfo info, String name) {
        var headers = info.getHeaders();
        var values = headers == null ? null : headers.get(name);
        return values == null || values.isEmpty() ? null : HeaderValue.decode(values.get(0));
    }

    private static String read(io.nats.client.ObjectStore store, String key) throws Exception {
        var out = new ByteArrayOutputStream();
        store.get(key, out);
        return out.toString(StandardCharsets.UTF_8);
    }

    /**
     * The headers as NATS headers. A value that is not printable ASCII (an argument with {@code é}, or a
     * line break in pretty-printed arguments) is encoded by {@link HeaderValue}, so it reads back as written.
     */
    static Headers natsHeaders(Map<String, String> values) {
        var headers = new Headers();
        values.forEach((k, v) -> headers.put(k, v == null ? "" : HeaderValue.encode(v)));
        return headers;
    }

    private static Map<String, Object> reference(String bucket, String agent, String tool, String key, int bytes,
                                                 Map<String, String> headers) {
        var ref = new LinkedHashMap<String, Object>();
        ref.put("bucket", bucket);
        ref.put("key", key);
        ref.put("bytes", bytes);
        ref.put("agent", agent);
        ref.put("tool", tool);
        ref.put("createdAt", Instant.now().toString());
        String type = headers.get(CallHeaders.CONTENT_TYPE);
        if (type != null) {
            ref.put("contentType", type);
        }
        String rows = headers.get(CallHeaders.ROWS);
        if (rows != null) {
            ref.put("rows", Long.parseLong(rows));
        }
        return ref;
    }
}
