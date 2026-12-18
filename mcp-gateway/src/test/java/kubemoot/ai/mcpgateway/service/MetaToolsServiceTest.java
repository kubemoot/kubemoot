package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import kubemoot.ai.mcpgateway.model.ToolInfo;
import kubemoot.ai.mcpgateway.model.ToolSearchResult;
import org.junit.jupiter.api.Test;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyInt;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/** The two meta-tools an agent uses to find and load tools, and what each answers. */
class MetaToolsServiceTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();

    private final McpClientManager manager = mock(McpClientManager.class);
    private final ToolSearchService search = mock(ToolSearchService.class);
    private final McpGatewayProperties properties = new McpGatewayProperties();

    private MetaToolsService service(ToolSearchService searchService) {
        return service(searchService, null);
    }

    private MetaToolsService service(ToolSearchService searchService, CrewAsker asker) {
        return new MetaToolsService(searchService, manager, properties, MAPPER, asker);
    }

    private CrewAsker.CrewAskException failure(CrewAsker.Reason reason) {
        return new CrewAsker.CrewAskException(reason, "test");
    }

    private JsonNode run(MetaToolsService service, String tool, Map<String, Object> args) throws Exception {
        return MAPPER.readTree(service.executeMetaTool(tool, args));
    }

    @Test
    void listsBothMetaToolsAndRecognisesOnlyThoseNames() {
        MetaToolsService service = service(search);
        List<String> names = service.getMetaTools().stream().map(ToolInfo::name).toList();
        assertEquals(List.of("search_tools", "load_tools"), names);
        assertTrue(service.isMetaTool("search_tools"));
        assertTrue(service.isMetaTool("load_tools"));
        assertFalse(service.isMetaTool("echo"));
        assertFalse(service.isMetaTool(null));
    }

    @Test
    void anUnknownMetaToolIsRefused() {
        assertThrows(IllegalArgumentException.class, () -> service(search).executeMetaTool("nope", Map.of()));
    }

    @Test
    void searchReturnsEachMatchWithItsServerAndScore() throws Exception {
        when(search.searchTools("weather", 3)).thenReturn(
            List.of(new ToolSearchResult("wx", "forecast", "Gets a forecast", 0.9, Map.of())));
        JsonNode out = run(service(search), "search_tools", Map.of("query", "weather", "top_k", 3));
        assertEquals(1, out.get("count").asInt());
        assertEquals("wx", out.get("results").get(0).get("server").asText());
        assertEquals("forecast", out.get("results").get(0).get("tool").asText());
        assertEquals(0.9, out.get("results").get(0).get("score").asDouble());
    }

    @Test
    void searchWithoutTopKOrWithNonPositiveTopKUsesTheConfiguredMaximum() throws Exception {
        properties.getMetaTools().setMaxResultsPerSearch(7);
        when(search.searchTools(anyString(), anyInt())).thenReturn(List.of());
        MetaToolsService service = service(search);

        run(service, "search_tools", Map.of("query", "a", "top_k", 0));
        verify(search).searchTools("a", 7);

        // A top_k that is not a number is the default of 10, which is positive and used as given.
        run(service, "search_tools", Map.of("query", "b", "top_k", "many"));
        verify(search).searchTools("b", 10);
    }

    @Test
    void searchWithNoIndexSaysSoInsteadOfFailing() throws Exception {
        JsonNode out = run(service(null), "search_tools", Map.of("query", "x"));
        assertEquals("Tool search not available", out.get("error").asText());
        assertTrue(out.get("message").asText().contains("tool-index"));
    }

    @Test
    void anEmptySearchWithoutDiscoveryReturnsAnEmptyList() throws Exception {
        when(search.searchTools(anyString(), anyInt())).thenReturn(List.of());
        JsonNode out = run(service(search), "search_tools", Map.of("query", "x"));
        assertEquals(0, out.get("count").asInt());
        assertEquals(0, out.get("results").size());
    }

    // Removes: anEmptySearchWithDiscoveryTellsTheAgentToRetry (replaced by anEmptySearchWithDiscoveryAsksTheCrewAndTellsTheAgentToRetry).
    // Jonathan decided on 2026-12-18 that discovery is asked of a crew through its door, so the agent URL property is gone.
    @Test
    void anEmptySearchWithDiscoveryAsksTheCrewAndTellsTheAgentToRetry() throws Exception {
        properties.getMetaTools().getDiscovery().setEnabled(true);
        when(search.searchTools(anyString(), anyInt())).thenReturn(List.of());
        List<String> asked = new ArrayList<>();
        CrewAsker crew = question -> {
            asked.add(question);
            return new CompletableFuture<>();
        };
        JsonNode out = run(service(search, crew), "search_tools", Map.of("query", "x"));
        assertEquals("searching", out.get("status").asText());
        assertEquals("x", out.get("query").asText());
        assertEquals(0, out.get("count").asInt());
        assertEquals(1, asked.size());
        assertTrue(asked.get(0).contains("x"));
    }

    @Test
    void aDoorThatRefusesOrCannotBeReachedIsAPlainUnavailableResultNamingTheReason() throws Exception {
        properties.getMetaTools().getDiscovery().setEnabled(true);
        when(search.searchTools(anyString(), anyInt())).thenReturn(List.of());
        for (CrewAsker.Reason reason : List.of(CrewAsker.Reason.REFUSED, CrewAsker.Reason.UNREACHABLE)) {
            CrewAsker crew = question -> {
                throw failure(reason);
            };
            JsonNode out = run(service(search, crew), "search_tools", Map.of("query", "x"));
            assertEquals("unavailable", out.get("status").asText());
            assertEquals(reason.label(), out.get("reason").asText());
        }
    }

    @Test
    void aCrewThatEndedWithNoAnswerIsReportedOnTheNextSearchAndThenAskedAgain() throws Exception {
        properties.getMetaTools().getDiscovery().setEnabled(true);
        when(search.searchTools(anyString(), anyInt())).thenReturn(List.of());
        CompletableFuture<String> pending = new CompletableFuture<>();
        MetaToolsService service = service(search, question -> pending);
        assertEquals("searching", run(service, "search_tools", Map.of("query", "x")).get("status").asText());

        pending.completeExceptionally(failure(CrewAsker.Reason.NO_ANSWER));
        JsonNode out = run(service, "search_tools", Map.of("query", "x"));
        assertEquals("unavailable", out.get("status").asText());
        assertEquals("NoAnswer", out.get("reason").asText());
        assertEquals("searching", run(service, "search_tools", Map.of("query", "x")).get("status").asText());
    }

    @Test
    void repeatedEmptySearchesJoinTheQuestionInFlightInsteadOfAskingAgain() throws Exception {
        properties.getMetaTools().getDiscovery().setEnabled(true);
        when(search.searchTools(anyString(), anyInt())).thenReturn(List.of());
        AtomicInteger asked = new AtomicInteger();
        CompletableFuture<String> pending = new CompletableFuture<>();
        MetaToolsService service = service(search, question -> {
            asked.incrementAndGet();
            return pending;
        });
        for (String query : List.of("find x", "find x", "  Find   X ")) {
            assertEquals("searching", run(service, "search_tools", Map.of("query", query)).get("status").asText());
        }
        assertEquals(1, asked.get(), "one in-flight question per normalized query");
        assertEquals("searching", run(service, "search_tools", Map.of("query", "other")).get("status").asText());
        assertEquals(2, asked.get(), "another query is its own question");

        pending.complete("done");
        run(service, "search_tools", Map.of("query", "find x"));
        assertEquals(3, asked.get(), "a finished question is asked again");
    }

    @Test
    void aFailureIsRememberedPerQueryNotOnce() throws Exception {
        properties.getMetaTools().getDiscovery().setEnabled(true);
        when(search.searchTools(anyString(), anyInt())).thenReturn(List.of());
        Map<String, CompletableFuture<String>> byQuestion = new HashMap<>();
        MetaToolsService service = service(search, question -> byQuestion.computeIfAbsent(question, q -> new CompletableFuture<>()));
        run(service, "search_tools", Map.of("query", "a"));
        run(service, "search_tools", Map.of("query", "b"));
        byQuestion.values().forEach(f -> f.completeExceptionally(failure(CrewAsker.Reason.NO_ANSWER)));
        assertEquals("unavailable", run(service, "search_tools", Map.of("query", "a")).get("status").asText());
        assertEquals("unavailable", run(service, "search_tools", Map.of("query", "b")).get("status").asText());
    }

    @Test
    void discoveryWithoutACrewAskerLeavesAnEmptySearchEmpty() throws Exception {
        properties.getMetaTools().getDiscovery().setEnabled(true);
        when(search.searchTools(anyString(), anyInt())).thenReturn(List.of());
        JsonNode out = run(service(search, null), "search_tools", Map.of("query", "x"));
        assertEquals(0, out.get("results").size());
    }

    @Test
    void loadReportsLoadedEmptyAndFailedServersSeparately() throws Exception {
        when(manager.getToolsForServer("a")).thenReturn(List.of(
            new ToolInfo("t1", "d", Map.of(), "a", "a"), new ToolInfo("t2", "d", Map.of(), "a", "a")));
        when(manager.getToolsForServer("b")).thenReturn(List.of());
        when(manager.getToolsForServer("c")).thenThrow(new IllegalStateException("gone"));
        JsonNode servers = run(service(search), "load_tools", Map.of("servers", List.of("a", "b", "c"))).get("servers");

        assertEquals("loaded", servers.get("a").get("status").asText());
        assertEquals(2, servers.get("a").get("toolCount").asInt());
        assertEquals("empty", servers.get("b").get("status").asText());
        assertEquals("error", servers.get("c").get("status").asText());
        assertEquals("gone", servers.get("c").get("message").asText());
        verify(manager).getToolsForServer(eq("a"));
    }

    @Test
    void loadWithNoServersIsAnError() throws Exception {
        MetaToolsService service = service(search);
        assertEquals("No servers specified", run(service, "load_tools", Map.of("servers", List.of())).get("error").asText());
        assertEquals("No servers specified", run(service, "load_tools", new HashMap<>()).get("error").asText());
    }

    private static final CallerScope ONLY_ECHO = (server, tool) -> "wx".equals(server) && "forecast".equals(tool);

    @Test
    void aScopedSearchAsksForTheCallersScopeAndNamesNothingElse() throws Exception {
        when(search.searchTools(eq("weather"), eq(3), any(CallerScope.class))).thenAnswer(call -> {
            CallerScope scope = call.getArgument(2);
            return List.of(new ToolSearchResult("wx", "forecast", "Gets a forecast", 0.9, Map.of()),
                    new ToolSearchResult("wx", "radar", "Radar", 0.8, Map.of())).stream()
                .filter(r -> scope.allows(r.serverName(), r.toolName())).toList();
        });
        JsonNode out = MAPPER.readTree(service(search).executeMetaTool("search_tools",
            Map.of("query", "weather", "top_k", 3), ONLY_ECHO));
        assertEquals(1, out.get("count").asInt());
        assertEquals("forecast", out.get("results").get(0).get("tool").asText());
    }

    @Test
    void aSearchWithNoScopeUsesTheUnscopedSearch() throws Exception {
        when(search.searchTools("weather", 3)).thenReturn(
            List.of(new ToolSearchResult("wx", "forecast", "d", 0.9, Map.of())));
        JsonNode out = MAPPER.readTree(service(search).executeMetaTool("search_tools",
            Map.of("query", "weather", "top_k", 3), CallerScope.unrestricted()));
        assertEquals(1, out.get("count").asInt());
    }

    @Test
    void aLoadListsOnlyTheToolsTheCallerMayUseAndHidesAServerItMayUseNoneOf() throws Exception {
        when(manager.getToolsForServer("wx")).thenReturn(List.of(tool("wx", "forecast"), tool("wx", "radar")));
        when(manager.getToolsForServer("fs")).thenReturn(List.of(tool("fs", "read")));
        JsonNode out = MAPPER.readTree(service(search).executeMetaTool("load_tools",
            Map.of("servers", List.of("wx", "fs")), ONLY_ECHO));
        assertEquals(1, out.at("/servers/wx/toolCount").asInt());
        assertEquals("forecast", out.at("/servers/wx/tools/0").asText());
        assertEquals("empty", out.at("/servers/fs/status").asText(), "a server of no allowed tool looks like one with none");
        assertFalse(out.toString().contains("radar"));
        assertFalse(out.toString().contains("read"));
    }

    @Test
    void aCallerNothingVouchesForLoadsAndFindsNothing() throws Exception {
        when(manager.getToolsForServer("wx")).thenReturn(List.of(tool("wx", "forecast")));
        JsonNode out = MAPPER.readTree(service(search).executeMetaTool("load_tools",
            Map.of("servers", List.of("wx")), CallerScope.none()));
        assertEquals("empty", out.at("/servers/wx/status").asText());
    }

    private static ToolInfo tool(String server, String name) {
        return new ToolInfo(name, "", Map.of(), server + "-id", server);
    }
}
