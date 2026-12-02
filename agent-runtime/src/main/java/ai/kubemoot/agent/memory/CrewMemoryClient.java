package ai.kubemoot.agent.memory;

import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.nats.CrewScope;
import ai.kubemoot.agent.nats.NatsConnectionProvider;
import ai.kubemoot.agent.requester.Principal;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
import io.nats.client.Connection;
import io.nats.client.KeyValue;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.inject.Inject;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.time.Instant;
import java.util.ArrayList;
import java.util.List;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * Crew working memory — per-cluster facts the crew learns at runtime and
 * recalls later, so it stops re-discovering what it already figured out.
 *
 * <p>Backed by the NATS KV bucket {@code kubemoot_crew_memory} (provisioned by
 * the operator's nats-streams-job). Keys are namespace- and crew-scoped:
 * {@code <namespace>.<crew>.<topic>.<key>} (see
 * {@link ai.kubemoot.agent.nats.CrewScope#memoryKey}). Values are JSON {@code {value, learnedBy,
 * learnedAt}}. NATS KV is the existing persistent-state backbone (server
 * state, agent state) — it survives pod restarts and needs no PVC, unlike a
 * file-backed memory server. See tasks/notes/Crew Working Memory.md.
 *
 * <h3>Two scopes</h3>
 * <p><b>Crew scope</b> holds facts about the cluster and the domain; every turn of the crew
 * recalls them, whoever asks. <b>Person scope</b> holds facts about the person asking, under
 * {@code <ns>.<crew>.u.<principalId>.<topic>.<key>}. It exists only when the installer turns
 * it on ({@code Crew.spec.memory.personScope}) and the turn has a verified person. The
 * runtime takes the person from the turn's verified principal, never from the model's text:
 * a model chooses the scope of a fact, not whose memory it lands in. A person's facts are
 * recalled only into that person's turns and expire {@code personRetentionSeconds} after
 * they were last written.
 *
 * <h3>Two access paths</h3>
 * <ul>
 *   <li><b>Read = auto-injection</b>: {@link #recallForContext()} returns the
 *       crew's known facts formatted for the system prompt. ChatService injects
 *       this every discussion query (RAG-style) so agents START already knowing
 *       what the crew learned — they don't have to choose to look it up.</li>
 *   <li><b>Write = structured directive</b>: agents emit a {@code REMEMBER:}
 *       line when they learn a durable fact (guided by ADL, the same convention
 *       as {@code TOOL_GAP:}). {@link #persistFromResponse} parses and stores
 *       them. LLM-driven, no separate component.</li>
 * </ul>
 *
 * <p>Native-safe: reads via {@code mapper.readTree()} (never {@code readValue}
 * of a record — fails silently in GraalVM native). Degrades to no-op when NATS
 * is unavailable, exactly like {@link ai.kubemoot.agent.modelserver.ServerSelector}.
 */
@ApplicationScoped
public class CrewMemoryClient {

    private static final Logger log = LoggerFactory.getLogger(CrewMemoryClient.class);

    /** Must match the bucket the operator's nats-streams-job creates. */
    static final String MEMORY_BUCKET = "kubemoot_crew_memory";

    // JSON field names for the stored fact value {value, learnedBy, learnedAt, usedAt}.
    private static final String F_VALUE = "value";
    private static final String F_LEARNED_BY = "learnedBy";
    private static final String F_LEARNED_IN_THREAD = "learnedInThread";
    private static final String F_LEARNED_AT = "learnedAt";
    private static final String F_USED_AT = "usedAt";

    /**
     * On recall, a fact older than this gets its {@code usedAt} refreshed
     * (touch-on-read) so LRU eviction keeps frequently-used facts and drops
     * abandoned ones. Throttled so recall doesn't rewrite on every query.
     */
    private static final java.time.Duration TOUCH_AFTER = java.time.Duration.ofHours(6);

    // Max chars of a fact value echoed into conflict logs (longer values are ellipsized).
    private static final int LOG_VALUE_CHARS = 80;

    /**
     * REMEMBER: &lt;topic&gt; | &lt;key&gt; | &lt;value&gt;
     * Structured directive an agent emits to persist a learned fact. Topic and
     * key are short identifiers; value is free text. Same structured-output
     * convention as TOOL_GAP: / NOTHING_TO_ADD.
     */
    static final Pattern REMEMBER_LINE =
            Pattern.compile("(?m)^\\s*REMEMBER:\\s*([^|]+?)\\s*\\|\\s*([^|]+?)\\s*\\|\\s*(.+?)\\s*$");

    /**
     * REMEMBER_PERSON: &lt;topic&gt; | &lt;key&gt; | &lt;value&gt; keeps a fact about the person
     * asking, in person scope. Same grammar as {@link #REMEMBER_LINE}.
     */
    static final Pattern REMEMBER_PERSON_LINE =
            Pattern.compile("(?m)^\\s*REMEMBER_PERSON:\\s*([^|]+?)\\s*\\|\\s*([^|]+?)\\s*\\|\\s*(.+?)\\s*$");

    /** The most facts one person has in one crew; the least recently written go first. */
    static final int PERSON_MAX_FACTS = 200;

    /** Used when the operator gives no usable person retention: the shortest of the defaults. */
    private static final long DEFAULT_PERSON_RETENTION_MILLIS = 30L * 24 * 60 * 60 * 1000;

    private static final String HEADING_CREW = "## Crew Working Memory\n";
    private static final String HEADING_PERSON = "## Facts About The Person Asking\n";

    private final NatsConnectionProvider natsProvider;
    private final ObjectMapper objectMapper;
    // Declarative GC/injection policy from Crew.spec.memory (operator → env).
    private final boolean enabled;
    private final int maxFacts;
    private final int injectLimit;
    private final long ttlMillis;
    private final boolean verifyOnAdd;
    private final boolean personScopeEnabled;
    private final long personRetentionMillis;

    @Inject
    public CrewMemoryClient(NatsConnectionProvider natsProvider, ObjectMapper objectMapper,
                            AgentProperties properties) {
        this.natsProvider = natsProvider;
        this.objectMapper = objectMapper;
        var mem = properties.memory();
        this.enabled = mem.enabled();
        this.maxFacts = mem.maxFacts();
        this.injectLimit = mem.injectLimit();
        this.ttlMillis = mem.ttlDays() * 24L * 60L * 60L * 1000L;
        this.verifyOnAdd = mem.verifyOnAdd();
        this.personScopeEnabled = mem.personScopeEnabled();
        this.personRetentionMillis = mem.personRetentionSeconds() > 0
                ? mem.personRetentionSeconds() * 1000L : DEFAULT_PERSON_RETENTION_MILLIS;
    }

    /**
     * Recall the crew's facts RELEVANT to this query, formatted for system-prompt
     * injection. Relevance keeps injection small even when storage is large:
     * facts whose topic/key/value share a token with the query rank first; the
     * rest fill by recency. Capped at the crew's {@code injectLimit}. Empty when
     * memory is disabled/empty or NATS is down.
     *
     * @param query the user message (relevance signal); may be null/blank, then
     *              facts are selected purely by recency.
     */
    public String recallForContext(String query) {
        return recallForContext(query, null);
    }

    /**
     * As {@link #recallForContext(String)}, and, when the crew keeps facts about people and the
     * principal is a verified person, that person's own facts. Another person's facts are never
     * read: the person's key prefix is built from this principal's id alone. An anonymous turn
     * gets crew scope only.
     */
    public String recallForContext(String query, Principal principal) {
        if (!enabled || injectLimit <= 0) return "";
        KeyValue kv = bucket();
        if (kv == null) return "";
        String personId = personScopeEnabled ? verifiedPersonId(principal) : null;
        List<Fact> crewFacts = readFacts(kv);
        List<Fact> personFacts = personId == null ? new ArrayList<>() : readPersonFacts(kv, personId);
        if (crewFacts.isEmpty() && personFacts.isEmpty() && !personScopeEnabled) return "";
        var qTokens = tokens(query);
        var sb = new StringBuilder();
        appendSection(sb, crewFacts, qTokens, kv, true);
        appendSection(sb, personFacts, qTokens, kv, false);
        sb.append(scopeNote(personId != null)).append("\n");
        return sb.toString();
    }

    /**
     * One recalled section: the crew's facts or the person's, ranked by relevance to the query
     * and then recency, under its own heading. Nothing is added for no facts.
     */
    private void appendSection(StringBuilder sb, List<Fact> facts, java.util.Set<String> qTokens, KeyValue kv,
                               boolean crewScope) {
        if (facts.isEmpty()) return;
        // Rank by query relevance first (facts sharing a token with the query), then by recency.
        // Keeps injection small + targeted even with large storage - a GPU query surfaces GPU
        // facts, not the whole memory.
        rankByRelevanceThenRecency(facts, qTokens);
        sb.append(crewScope ? HEADING_CREW : HEADING_PERSON);
        sb.append(crewScope
                ? "Facts the crew learned in earlier work. Re-verify a fact that looks stale.\n"
                : "What this person told the crew earlier. It is shown only in their own conversations.\n");
        appendInjectedFacts(sb, facts, kv, crewScope);
        sb.append("\n");
    }

    /** What each scope is, as plain statements; which one applies depends on the crew and the turn. */
    private String scopeNote(boolean hasPerson) {
        if (!personScopeEnabled) {
            return "This crew does not keep facts about people.";
        }
        if (!hasPerson) {
            return "This conversation has no verified person, so facts about the person asking are not kept.";
        }
        return "A REMEMBER: line keeps a fact about the cluster or domain for every asker. "
                + "A REMEMBER_PERSON: line keeps a fact about the person asking, shown only to them.";
    }

    /** The principal's id when it is a verified person whose id is usable in a key; otherwise null. */
    static String verifiedPersonId(Principal principal) {
        if (principal == null || Principal.KIND_ANONYMOUS.equals(principal.kind())
                || !CrewScope.validPersonId(principal.id())) {
            return null;
        }
        return principal.id();
    }

    /**
     * Sort facts by query relevance (higher first), then by recency (most-recent
     * first). In-place; same ordering as the prior inline comparator.
     */
    private static void rankByRelevanceThenRecency(List<Fact> facts, java.util.Set<String> qTokens) {
        facts.sort((a, b) -> {
            int ra = relevance(a, qTokens);
            int rb = relevance(b, qTokens);
            if (ra != rb) return Integer.compare(rb, ra);          // higher relevance first
            return Long.compare(b.usedAtMillis, a.usedAtMillis);   // then most-recent
        });
    }

    /**
     * Append up to {@code injectLimit} facts to the system-prompt buffer, touching
     * each (throttled) so LRU keeps facts that are actually used.
     */
    private void appendInjectedFacts(StringBuilder sb, List<Fact> facts, KeyValue kv, boolean touchOnRead) {
        long now = System.currentTimeMillis();
        int limit = Math.min(injectLimit, facts.size());
        for (int i = 0; i < limit; i++) {
            Fact f = facts.get(i);
            sb.append("- [").append(f.topic).append("] ").append(f.key)
              .append(" = ").append(f.value).append("\n");
            // Touch-on-read (throttled): refresh usedAt so LRU keeps facts that
            // are actually used and evicts abandoned ones.
            if (touchOnRead && now - f.usedAtMillis > TOUCH_AFTER.toMillis()) {
                touch(kv, f);
            }
        }
    }

    /** Lowercased word tokens (len ≥ 3) of a string, for cheap relevance overlap. */
    static java.util.Set<String> tokens(String s) {
        var set = new java.util.HashSet<String>();
        if (s == null) return set;
        for (String t : s.toLowerCase().split("[^a-z0-9]+")) {
            if (t.length() >= 3) set.add(t);
        }
        return set;
    }

    /** Count of query tokens appearing in a fact's topic/key/value. 0 = not relevant. */
    private static int relevance(Fact f, java.util.Set<String> qTokens) {
        if (qTokens.isEmpty()) return 0;
        String hay = (f.topic + " " + f.key + " " + f.value).toLowerCase();
        int score = 0;
        for (String t : qTokens) {
            if (hay.contains(t)) score++;
        }
        return score;
    }

    /**
     * Parse and persist any {@code REMEMBER:} directives in an agent response.
     * Returns the response with those lines stripped (they are control
     * directives, not user-facing content). No-op when NATS is unavailable.
     */
    public String persistFromResponse(String response, String learnedBy) {
        persistDirectives(response, learnedBy);
        return stripDirectives(response);
    }

    /**
     * Persist the {@code REMEMBER:} directives found in text the agent itself
     * wrote. Callers must never pass tool output: that would let tool data write
     * crew memory. Returns the number stored; no-op when memory is disabled.
     */
    public int persistDirectives(String agentText, String learnedBy) {
        return persistDirectives(agentText, learnedBy, null);
    }

    /**
     * As {@link #persistDirectives(String, String)}, and records the discussion thread
     * the facts were learned in, so a person can take away the facts a conversation
     * taught the crew. A blank thread records none.
     */
    public int persistDirectives(String agentText, String learnedBy, String learnedInThread) {
        return persistDirectives(agentText, learnedBy, learnedInThread, null);
    }

    /**
     * As above, and persists the {@code REMEMBER_PERSON:} directives in the person scope of
     * {@code principal}, the verified principal of the turn the text answers. A person fact
     * is dropped, and logged without its content, when the crew does not keep facts about
     * people or the principal is not a verified person. The principal comes only from the turn
     * (the caller of the request), never from the text.
     */
    public int persistDirectives(String agentText, String learnedBy, String learnedInThread, Principal principal) {
        if (!enabled || agentText == null || !hasDirective(agentText)) {
            return 0;
        }
        int count = 0;
        Matcher m = REMEMBER_LINE.matcher(agentText);
        while (m.find()) {
            remember(m.group(1), m.group(2), m.group(3), learnedBy, learnedInThread);
            count++;
        }
        if (count > 0) {
            log.info("Persisted {} crew-memory fact(s) from {}", count, learnedBy);
        }
        return count + persistPersonDirectives(agentText, learnedBy, learnedInThread, principal);
    }

    private int persistPersonDirectives(String agentText, String learnedBy, String thread, Principal principal) {
        String personId = personScopeEnabled ? verifiedPersonId(principal) : null;
        int stored = 0;
        int dropped = 0;
        Matcher m = REMEMBER_PERSON_LINE.matcher(agentText);
        while (m.find()) {
            if (personId == null) {
                dropped++;
            } else if (rememberPerson(personId, m.group(1), m.group(2), m.group(3), learnedBy, thread)) {
                stored++;
            }
        }
        if (dropped > 0) {
            log.info("Dropped {} person-scope fact(s) from {}: {}", dropped, learnedBy, personScopeEnabled
                    ? "the turn has no verified person" : "this crew does not keep facts about people");
        }
        if (stored > 0) {
            log.info("Persisted {} person-scope fact(s) from {}", stored, learnedBy);
        }
        return stored;
    }

    private static boolean hasDirective(String text) {
        return text.contains("REMEMBER:") || text.contains("REMEMBER_PERSON:");
    }

    /** The text without its {@code REMEMBER:} lines (control directives, not content). */
    public String stripDirectives(String response) {
        if (response == null || response.isEmpty() || !hasDirective(response)) {
            return response;
        }
        String crew = REMEMBER_LINE.matcher(response).replaceAll("");
        return REMEMBER_PERSON_LINE.matcher(crew).replaceAll("").strip();
    }

    /**
     * Write one fact. Crew-scoped key; value carries provenance. No-op if NATS
     * down or memory disabled. When {@code verifyOnAdd} is set, vets against the
     * existing same-key fact: identical value → touch only (dedup, no rewrite);
     * different value → supersede and log (conflict resolved by fresh discovery,
     * prior kept in KV history). Cross-key dedup/conflict is handled upstream by
     * the LLM, which sees relevant memory via injection.
     */
    public void remember(String topic, String key, String value, String learnedBy) {
        remember(topic, key, value, learnedBy, null);
    }

    /** As {@link #remember(String, String, String, String)}, with the thread the fact was learned in. */
    public void remember(String topic, String key, String value, String learnedBy, String learnedInThread) {
        if (!enabled) return;
        KeyValue kv = bucket();
        if (kv == null) return;
        String nk = natsKey(topic, key);
        String newVal = value.strip();
        try {
            if (verifyOnAdd) {
                var existing = kv.get(nk);
                if (existing != null && existing.getValue() != null) {
                    JsonNode prev = objectMapper.readTree(existing.getValue());
                    String prevVal = prev.path(F_VALUE).asText("");
                    if (prevVal.equals(newVal)) {
                        // Duplicate — just refresh usage, don't rewrite.
                        touch(kv, new Fact(nk, topic, key, newVal,
                                prev.path(F_LEARNED_BY).asText(""), prev.path(F_LEARNED_IN_THREAD).asText(""),
                                prev.path(F_LEARNED_AT).asText(""), 0L));
                        return;
                    }
                    log.info("Crew-memory conflict on {}: superseding {} -> {} (fresh discovery wins)",
                            nk, truncate(prevVal), truncate(newVal));
                }
            }
            String now = Instant.now().toString();
            kv.put(nk, factJson(newVal, learnedBy, learnedInThread, now, now));
            enforceCap(kv);
        } catch (Exception e) {
            log.debug("Failed to remember {}/{}: {}", topic, key, LogContent.reason(e));
        }
    }

    /**
     * Write one fact into one person's scope: {@code <ns>.<crew>.u.<id>.<topic>.<key>}. The
     * fact is always rewritten, which renews its retention. The id must be a verified
     * principal's usable id; callers get it from {@link #verifiedPersonId}. Returns whether it
     * was stored.
     */
    boolean rememberPerson(String personId, String topic, String key, String value, String learnedBy,
                           String learnedInThread) {
        if (!enabled || !personScopeEnabled || !CrewScope.validPersonId(personId)) return false;
        KeyValue kv = bucket();
        if (kv == null) return false;
        String nk = natsProvider.scope().personMemoryKey(personId, topic, key);
        try {
            String now = Instant.now().toString();
            kv.put(nk, factJson(value.strip(), learnedBy, learnedInThread, now, now));
            enforcePersonCap(kv, personId);
            return true;
        } catch (Exception e) {
            log.debug("Failed to remember a person-scope fact: {}", LogContent.reason(e));
            return false;
        }
    }

    private static String truncate(String s) {
        if (s == null) return "";
        if (s.length() <= LOG_VALUE_CHARS) return s;
        return s.substring(0, LOG_VALUE_CHARS - 3) + "...";
    }

    // --- internals ---

    /** A stored fact's JSON; the learned-in thread is written only when known. */
    private byte[] factJson(String value, String learnedBy, String learnedInThread, String learnedAt, String usedAt)
            throws java.io.IOException {
        ObjectNode v = objectMapper.createObjectNode();
        v.put(F_VALUE, value);
        v.put(F_LEARNED_BY, learnedBy == null ? "" : learnedBy);
        if (learnedInThread != null && !learnedInThread.isBlank()) {
            v.put(F_LEARNED_IN_THREAD, learnedInThread);
        }
        v.put(F_LEARNED_AT, learnedAt);
        v.put(F_USED_AT, usedAt);
        return objectMapper.writeValueAsBytes(v);
    }

    /** Refresh a fact's usedAt (LRU touch) without changing its value/provenance. */
    private void touch(KeyValue kv, Fact f) {
        try {
            kv.put(f.natsKey, factJson(f.value, f.learnedBy, f.learnedInThread, f.learnedAt, Instant.now().toString()));
        } catch (Exception e) {
            log.debug("Failed to touch crew-memory key {}: {}", f.natsKey, LogContent.reason(e));
        }
    }

    /**
     * Evict least-recently-used facts when this crew exceeds {@code maxFacts}.
     * Bounds growth from runaway/varying keys so the bucket never leaks. Called
     * after each write (cheap for small N).
     */
    private void enforceCap(KeyValue kv) {
        List<Fact> facts = readFacts(kv);
        int over = facts.size() - maxFacts;
        if (over <= 0) return;
        facts.sort((a, b) -> Long.compare(a.usedAtMillis, b.usedAtMillis)); // oldest first
        for (int i = 0; i < over; i++) {
            try {
                kv.delete(facts.get(i).natsKey);
                log.info("Evicted LRU crew-memory fact {} (over cap by {})", facts.get(i).natsKey, over);
            } catch (Exception e) {
                log.debug("Failed to evict {}: {}", facts.get(i).natsKey, LogContent.reason(e));
            }
        }
    }

    /** The crew-scope facts: person-scope keys sit under the crew's prefix too and are skipped. */
    private List<Fact> readFacts(KeyValue kv) {
        CrewScope scope = natsProvider.scope();
        return readFactsUnder(kv, scope.memoryPrefix(), k -> !scope.isPersonMemoryKey(k), ttlMillis);
    }

    /** One person's facts, from that person's key prefix only; expired ones are pruned and left out. */
    private List<Fact> readPersonFacts(KeyValue kv, String personId) {
        return readFactsUnder(kv, natsProvider.scope().personMemoryPrefix(personId), k -> true, personRetentionMillis);
    }

    private List<Fact> readFactsUnder(KeyValue kv, String prefix, java.util.function.Predicate<String> keep,
                                      long ttl) {
        List<Fact> facts = new ArrayList<>();
        if (kv == null) return facts;
        long now = System.currentTimeMillis();
        try {
            for (String k : ai.kubemoot.agent.nats.KvKeys.list(natsProvider.getConnection(), natsProvider.scope().memoryBucket())) {
                if (k.startsWith(prefix) && keep.test(k)) {
                    Fact f = readFact(kv, prefix, k, now, ttl);
                    if (f != null) facts.add(f);
                }
            }
        } catch (Exception e) {
            ai.kubemoot.agent.nats.KvKeys.warnReadFailure(log, MEMORY_BUCKET, "crew memory", e);
        }
        return facts;
    }

    /** Evict a person's least recently written facts above {@link #PERSON_MAX_FACTS}. */
    private void enforcePersonCap(KeyValue kv, String personId) {
        List<Fact> facts = readPersonFacts(kv, personId);
        int over = facts.size() - PERSON_MAX_FACTS;
        if (over <= 0) return;
        facts.sort((a, b) -> Long.compare(a.usedAtMillis, b.usedAtMillis));
        for (int i = 0; i < over; i++) {
            tryDelete(kv, facts.get(i).natsKey);
        }
    }

    /**
     * Read and parse a single crew-scoped key into a {@link Fact}. Returns null
     * when the entry is missing/unreadable or has expired (TTL); an expired
     * entry is pruned best-effort before returning null.
     */
    private Fact readFact(KeyValue kv, String prefix, String k, long now, long ttl) {
        try {
            var entry = kv.get(k);
            if (entry == null || entry.getValue() == null) return null;
            // readTree, NOT readValue(Record.class): native-safe.
            JsonNode n = objectMapper.readTree(entry.getValue());
            String[] parts = k.substring(prefix.length()).split("\\.", 2);
            String topic = parts.length > 0 ? parts[0] : "";
            String key = parts.length > 1 ? parts[1] : "";
            String learnedAt = n.path(F_LEARNED_AT).asText("");
            // usedAt defaults to learnedAt for back-compat with pre-LRU entries.
            String usedAt = n.path(F_USED_AT).asText(learnedAt);
            long usedMillis = parseMillis(usedAt);
            // App-level TTL: a fact not used/refreshed within ttlDays is
            // expired, so prune it and skip. Per-crew (the shared bucket's
            // own TTL can't be per-crew). usedMillis=0 (unparseable) is
            // treated as fresh to avoid deleting on a parse glitch.
            if (ttl > 0 && usedMillis > 0 && now - usedMillis > ttl) {
                tryDelete(kv, k);
                return null;
            }
            return new Fact(k, topic, key, n.path(F_VALUE).asText(""),
                    n.path(F_LEARNED_BY).asText(""), n.path(F_LEARNED_IN_THREAD).asText(""), learnedAt, usedMillis);
        } catch (Exception e) {
            log.debug("Skipping unreadable crew-memory key {}: {}", k, LogContent.reason(e));
            return null;
        }
    }

    /** Best-effort delete of a KV key; swallows failures (eviction is non-critical). */
    private void tryDelete(KeyValue kv, String k) {
        try {
            kv.delete(k);
        } catch (Exception ignore) {
            // best effort; a failed prune just leaves the expired entry for next pass
        }
    }

    private static long parseMillis(String iso) {
        try {
            return iso == null || iso.isEmpty() ? 0L : Instant.parse(iso).toEpochMilli();
        } catch (Exception e) {
            return 0L;
        }
    }

    private KeyValue bucket() {
        if (!natsProvider.isAvailable()) return null;
        Connection conn = natsProvider.getConnection();
        if (conn == null) return null;
        try {
            return conn.keyValue(natsProvider.scope().memoryBucket());
        } catch (Exception e) {
            log.debug("Crew-memory bucket {} unavailable: {}", MEMORY_BUCKET, LogContent.reason(e));
            return null;
        }
    }

    /** The namespace- and crew-scoped KV key for one fact. */
    String natsKey(String topic, String key) {
        return natsProvider.scope().memoryKey(topic, key);
    }

    private record Fact(String natsKey, String topic, String key, String value,
                        String learnedBy, String learnedInThread, String learnedAt, long usedAtMillis) {}
}
