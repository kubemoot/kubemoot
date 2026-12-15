package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.attribute.FileTime;
import java.time.Instant;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** Which tools each caller of the gateway's search and load tools sees. */
class CallerScopesTest {

    private static final String HEADER = "x-kubemoot-caller";
    private static final String ONE = "system:serviceaccount:crew-a:agent-one";
    private static final String TWO = "system:serviceaccount:crew-a:agent-two";
    private static final String LIST = "{\"callers\":{\"" + ONE + "\":[{\"server\":\"everything\",\"tool\":\"echo\"}],"
        + "\"" + TWO + "\":[]}}";

    @TempDir
    Path dir;

    private CallerScopes scopes(String header, Path file) {
        var props = new McpGatewayProperties();
        props.getCallers().setHeader(header);
        props.getCallers().setFile(file == null ? "" : file.toString());
        return new CallerScopes(props, new ObjectMapper());
    }

    private Path write(String json) throws IOException {
        Path file = dir.resolve("callers.json");
        Files.writeString(file, json);
        return file;
    }

    @Test
    void withNoHeaderConfiguredEveryCallerSeesEveryTool() {
        CallerScopes unscoped = scopes("", null);
        assertFalse(unscoped.scoped());
        assertTrue(unscoped.forSubject(null).allows("any", "tool"));
        assertTrue(unscoped.forSubject(ONE).isUnrestricted());
        assertTrue(CallerScopes.unscoped().forSubject("x").allows("s", "t"));
    }

    @Test
    void aCallerSeesOnlyItsOwnToolsOnTheServerItNames() throws IOException {
        CallerScopes scopes = scopes(HEADER, write(LIST));
        assertTrue(scopes.scoped());
        assertTrue(scopes.forSubject(ONE).allows("everything", "echo"));
        assertFalse(scopes.forSubject(ONE).allows("everything", "get-env"), "another tool of the same server");
        assertFalse(scopes.forSubject(ONE).allows("other", "echo"), "the same tool name on another server");
        assertFalse(scopes.forSubject(TWO).allows("everything", "echo"), "a caller with no tool");
        assertFalse(scopes.forSubject(ONE).isUnrestricted());
    }

    @Test
    void aCallerThatSendsNoSubjectOrAnUnknownOneSeesNothing() throws IOException {
        CallerScopes scopes = scopes(HEADER, write(LIST));
        assertFalse(scopes.forSubject(null).allows("everything", "echo"));
        assertFalse(scopes.forSubject(" ").allows("everything", "echo"));
        assertFalse(scopes.forSubject("system:serviceaccount:crew-a:stranger").allows("everything", "echo"));
    }

    @Test
    void aMissingListMeansNoCallerSeesAnyTool() {
        CallerScopes scopes = scopes(HEADER, dir.resolve("absent.json"));
        assertFalse(scopes.forSubject(ONE).allows("everything", "echo"));
        assertFalse(scopes(HEADER, null).forSubject(ONE).allows("everything", "echo"));
    }

    @Test
    void aListThatIsNotValidMeansNoCallerSeesAnyTool() throws IOException {
        assertFalse(scopes(HEADER, write("{not json")).forSubject(ONE).allows("everything", "echo"));
    }

    @Test
    void aChangedListIsReadAgainWithoutARestart() throws IOException {
        Path file = write("{\"callers\":{}}");
        CallerScopes scopes = scopes(HEADER, file);
        assertFalse(scopes.forSubject(ONE).allows("everything", "echo"));
        Files.writeString(file, LIST);
        Files.setLastModifiedTime(file, FileTime.from(Instant.now().plusSeconds(5)));
        assertTrue(scopes.forSubject(ONE).allows("everything", "echo"));
        Files.writeString(file, "{\"callers\":{}}");
        Files.setLastModifiedTime(file, FileTime.from(Instant.now().plusSeconds(10)));
        assertFalse(scopes.forSubject(ONE).allows("everything", "echo"), "a caller removed from the list");
    }

    @Test
    void theHeaderNameIsTrimmedAndReported() throws IOException {
        assertTrue(scopes(" " + HEADER + " ", write(LIST)).headerName().equals(HEADER));
    }

    @Test
    void theAdminTokenIsTheOperatorWithASubjectNoHeaderCanCarry() {
        var props = new McpGatewayProperties();
        props.getCallers().setHeader(HEADER);
        CallerScopes scopes = new CallerScopes(props, new ObjectMapper(), "admin-secret");
        var headers = new org.springframework.http.HttpHeaders();
        headers.setBearerAuth("admin-secret");

        CallerScopes.Caller operator = scopes.admit(headers).orElseThrow();

        assertEquals(CallerScopes.OPERATOR_SUBJECT, operator.subject());
        assertTrue(operator.scope().isUnrestricted());
        assertTrue(CallerScopes.OPERATOR_SUBJECT.indexOf('\u0000') >= 0, "a NUL no HTTP header value can carry");
    }

    @Test
    void aHeaderThatClaimsTheOperatorsSubjectIsRefused() {
        var props = new McpGatewayProperties();
        props.getCallers().setHeader(HEADER);
        CallerScopes scopes = new CallerScopes(props, new ObjectMapper(), "admin-secret");
        var headers = new org.springframework.http.HttpHeaders();
        headers.set(HEADER, CallerScopes.OPERATOR_SUBJECT);

        assertTrue(scopes.admit(headers).isEmpty());
    }

    @Test
    void aCallerNamedOperatorIsAnOrdinaryCallerWithNoToolsNotTheOperator() {
        var props = new McpGatewayProperties();
        props.getCallers().setHeader(HEADER);
        CallerScopes scopes = new CallerScopes(props, new ObjectMapper(), "admin-secret");
        var headers = new org.springframework.http.HttpHeaders();
        headers.set(HEADER, "operator");

        CallerScopes.Caller caller = scopes.admit(headers).orElseThrow();

        assertFalse(caller.scope().isUnrestricted());
        assertFalse(CallerScopes.OPERATOR_SUBJECT.equals(caller.subject()));
    }
}
