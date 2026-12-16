package ai.kubemoot.agent.memory;

import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.requester.Principal;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.enterprise.inject.Typed;
import jakarta.inject.Inject;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.io.IOException;
import java.net.URI;
import java.nio.file.Path;
import java.time.Duration;
import java.util.ArrayList;
import java.util.List;

/**
 * Crew memory in the Moot's store service. The store owns the schema and the data rule: how long a
 * fact lives, how many a scope holds, which are least recently used, what a credential looks like,
 * and who may be named as a source. This class only maps the turn onto the store's API: a crew's
 * facts in the crew scope, a person's in the person scope, both keyed by the topic and key the
 * agent wrote. A turn of a fitness trial reads and writes the trial's scope in place of the crew's
 * (the trial is on the turn's principal, which the gateway sets only for the fitness runner), and
 * touches no other scope differently.
 *
 * <p>Touch-on-read, the cap, the time to live and the same-key supersede are the store's own, and
 * a fact is linked to the keyed hash of the verified person who produced it when, and only
 * when, the store says it keeps people data.
 *
 * <p>Memory never fails a turn: an unreachable or refusing store means no recall and no writes.
 * Nothing about a person but the id the door gave them is ever sent: not the display name, not the
 * token (which only authenticates this pod).
 */
@ApplicationScoped
@Typed({StoreCrewMemory.class, CrewMemory.class})
public class StoreCrewMemory implements CrewMemory {

    private static final Logger log = LoggerFactory.getLogger(StoreCrewMemory.class);

    private static final String FIELD_SCOPE = "scope";
    private static final String SCOPE_MOOT = "moot";
    private static final String SCOPE_CREW = "crew";
    private static final String SCOPE_PERSON = "person";
    private static final String SCOPE_TRIAL = "trial";
    private static final String ATTR_TOPIC = "topic";
    private static final String ATTR_KEY = "key";
    private static final String ATTR_LEARNED_BY = "learnedBy";

    private final MootStoreClient store;
    private final ObjectMapper mapper;
    private final String crew;
    private final boolean enabled;
    private final int injectLimit;
    private final boolean personScopeEnabled;
    private final boolean mootRead;

    @Inject
    public StoreCrewMemory(AgentProperties properties, ObjectMapper mapper) {
        this(newClient(properties, mapper), mapper, properties);
    }

    StoreCrewMemory(MootStoreClient store, ObjectMapper mapper, AgentProperties properties) {
        var mem = properties.memory();
        this.store = store;
        this.mapper = mapper;
        this.crew = properties.crew().orElse(null);
        this.enabled = mem.enabled();
        this.injectLimit = mem.injectLimit();
        this.personScopeEnabled = mem.personScopeEnabled();
        this.mootRead = mem.mootRead();
    }

    /**
     * The client for the configured store, or null when there is no URL: the flag is on and the
     * address is missing, which keeps no memory rather than failing every turn.
     */
    private static MootStoreClient newClient(AgentProperties properties, ObjectMapper mapper) {
        var cfg = properties.memory().store();
        if (cfg.url().isEmpty()) {
            log.error("kubemoot.memory.store.enabled is true and kubemoot.memory.store.url is not set: "
                    + "crew memory is off until it is");
            return null;
        }
        return new MootStoreClient(URI.create(cfg.url().get()), Path.of(cfg.tokenFile()),
                Duration.ofMillis(cfg.timeoutMillis()), mapper);
    }

    @Override
    public String recallForContext(String query, Principal principal) {
        if (store == null || !enabled || injectLimit <= 0 || crew == null) {
            return "";
        }
        String personId = personIdOf(principal);
        List<String> crewLines = recall(crewScope(principal), crewRef(principal), query, null);
        List<String> personLines = personId == null ? List.of()
                : recall(SCOPE_PERSON, personId, query, principal.assertion());
        List<String> mootLines = mootRead ? recall(SCOPE_MOOT, null, query, null) : List.of();
        if (crewLines == null && personLines == null && mootLines == null) {
            return ""; // the store could not be asked: no memory this turn, never a failed turn
        }
        return render(orEmpty(mootLines), orEmpty(crewLines), orEmpty(personLines), personId != null);
    }

    private static List<String> orEmpty(List<String> lines) {
        return lines == null ? List.of() : lines;
    }

    private String render(List<String> mootLines, List<String> crewLines, List<String> personLines,
                           boolean hasPerson) {
        if (mootLines.isEmpty() && crewLines.isEmpty() && personLines.isEmpty() && !personScopeEnabled) {
            return "";
        }
        var sb = new StringBuilder();
        appendSection(sb, mootLines, MemoryPrompt.Scope.MOOT);
        appendSection(sb, crewLines, MemoryPrompt.Scope.CREW);
        appendSection(sb, personLines, MemoryPrompt.Scope.PERSON);
        sb.append(MemoryPrompt.scopeNote(personScopeEnabled, hasPerson)).append("\n");
        return sb.toString();
    }

    private static void appendSection(StringBuilder sb, List<String> lines, MemoryPrompt.Scope scope) {
        if (lines.isEmpty()) {
            return;
        }
        sb.append(MemoryPrompt.sectionHead(scope));
        lines.forEach(sb::append);
        sb.append("\n");
    }

    /**
     * The scope's facts for the question ({@code ref} is null for the Moot's), best first: relevant ones, then the most recently used,
     * which is the store's contract and the order the prompt has always had. Null when the store
     * could not be asked, which is not the same as having nothing to say.
     */
    private List<String> recall(String scope, String ref, String query, String assertion) {
        ObjectNode body = mapper.createObjectNode();
        scope(body, scope, ref);
        body.putObject("query").put("text", query == null ? "" : query).put("k", injectLimit);
        List<String> lines = new ArrayList<>();
        try {
            for (JsonNode hit : store.post("/v1/memory/recall", body, assertion).path("hits")) {
                JsonNode fact = hit.path("fact");
                JsonNode attrs = fact.path("attributes");
                String key = attrs.path(ATTR_KEY).asText(fact.path("id").asText(""));
                lines.add(MemoryPrompt.line(attrs.path(ATTR_TOPIC).asText(""), key, fact.path("text").asText("")));
            }
        } catch (IOException e) {
            log.debug("Memory recall unavailable: {}", LogContent.reason(e));
            return null;
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            return null;
        }
        return lines;
    }

    @Override
    public int persistDirectives(String agentText, String learnedBy, String learnedInThread, Principal principal) {
        if (!writes(agentText)) {
            return 0;
        }
        String personId = personIdOf(principal);
        String linked = linkedPerson(principal);
        int stored = 0;
        int dropped = 0;
        for (MemoryDirectives.Directive d : MemoryDirectives.parse(agentText)) {
            String owner = d.person() ? personId : linked;
            if (d.person() && owner == null) {
                dropped++;
            } else if (write(d, learnedBy, learnedInThread, owner, principal)) {
                stored++;
            }
        }
        logDropped(dropped, learnedBy);
        return stored;
    }

    private boolean writes(String agentText) {
        return store != null && enabled && crew != null && MemoryDirectives.hasDirective(agentText);
    }

    /**
     * The verified person whose scope a REMEMBER_PERSON fact goes to; null when the crew keeps none,
     * or when the door signed no assertion for the turn, which the store would refuse.
     */
    private String personIdOf(Principal principal) {
        return personScopeEnabled && asserted(principal) ? MemoryPrincipals.verifiedPersonId(principal) : null;
    }

    private static boolean asserted(Principal principal) {
        return principal != null && principal.assertion() != null && !principal.assertion().isBlank();
    }

    private void logDropped(int dropped, String learnedBy) {
        if (dropped > 0) {
            log.info("Dropped {} person-scope fact(s) from {}: {}", dropped, learnedBy, personScopeEnabled
                    ? "the turn has no verified person" : "this crew does not keep facts about people");
        }
    }

    /**
     * The person a crew fact is linked to, so erasing the person reaches it: the turn's verified id
     * when the store keeps people data, otherwise none. The store refuses an identified source
     * when it does not, so the answer is asked, not guessed.
     */
    private String linkedPerson(Principal principal) {
        String id = asserted(principal) ? MemoryPrincipals.verifiedPersonId(principal) : null;
        if (id == null) {
            return null;
        }
        try {
            return store.capabilities().people() ? id : null;
        } catch (IOException e) {
            return null;
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            return null;
        }
    }

    /**
     * Writes one directive; {@code owner} is the person the fact belongs to or is linked to, and the
     * asker's assertion goes with the request exactly when it names one.
     */
    private boolean write(MemoryDirectives.Directive d, String learnedBy, String thread, String owner,
                          Principal asker) {
        ObjectNode body = mapper.createObjectNode();
        if (d.person()) {
            scope(body, SCOPE_PERSON, owner);
        } else {
            scope(body, crewScope(asker), crewRef(asker));
        }
        fact(body.putObject("fact"), d, learnedBy, thread, owner);
        return stored(body, d, owner == null ? null : asker.assertion());
    }

    private static void fact(ObjectNode fact, MemoryDirectives.Directive d, String learnedBy, String thread,
                             String principal) {
        fact.put("id", d.topic() + "/" + d.key());
        fact.put("text", d.value().strip());
        ObjectNode attrs = fact.putObject("attributes");
        attrs.put(ATTR_TOPIC, d.topic());
        attrs.put(ATTR_KEY, d.key());
        putIfPresent(attrs, ATTR_LEARNED_BY, learnedBy);
        ObjectNode source = fact.putObject("source");
        putIfPresent(source, "conversationId", thread);
        putIfPresent(source, "principal", principal);
    }

    /** The scope a turn's crew facts live in: the trial's for a fitness trial, the crew's for every other turn. */
    private static String crewScope(Principal principal) {
        return trialOf(principal) == null ? SCOPE_CREW : SCOPE_TRIAL;
    }

    private String crewRef(Principal principal) {
        String trial = trialOf(principal);
        return trial == null ? crew : trial;
    }

    private static String trialOf(Principal principal) {
        return principal == null || principal.trial() == null || principal.trial().isBlank() ? null
                : principal.trial();
    }

    private static void putIfPresent(ObjectNode node, String field, String value) {
        if (value != null && !value.isBlank()) {
            node.put(field, value);
        }
    }

    private boolean stored(ObjectNode body, MemoryDirectives.Directive d, String assertion) {
        try {
            String status = store.post("/v1/memory/write", body, assertion).path("status").asText("");
            if ("rejected".equals(status)) {
                log.info("The store refused a {}-scope fact", d.person() ? SCOPE_PERSON : SCOPE_CREW);
                return false;
            }
            return true;
        } catch (IOException e) {
            log.debug("Failed to remember a fact: {}", LogContent.reason(e));
            return false;
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            return false;
        }
    }

    /** Adds the {@code scope} object (the scope's name and, when it has one, its ref) to a request body. */
    private static void scope(ObjectNode body, String scope, String ref) {
        ObjectNode node = body.putObject(FIELD_SCOPE);
        node.put(FIELD_SCOPE, scope);
        if (ref != null) {
            node.put("ref", ref);
        }
    }

    @Override
    public String stripDirectives(String response) {
        return MemoryDirectives.strip(response);
    }
}
