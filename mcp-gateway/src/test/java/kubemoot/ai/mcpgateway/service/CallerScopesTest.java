package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.authz.FakeVerifier;
import kubemoot.ai.mcpgateway.authz.Refusal;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import org.springframework.http.HttpHeaders;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.attribute.FileTime;
import java.time.Instant;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** Who a request is from, and which tools and folders that caller has. */
class CallerScopesTest {

    private static final String ONE = "system:serviceaccount:crew-a:agent-one";
    private static final String TWO = "system:serviceaccount:crew-a:agent-two";
    private static final String STRANGER = "system:serviceaccount:crew-a:stranger";
    private static final String SERVER = "everything";
    private static final String TOOL = "echo";
    private static final String ADMIN = "admin-secret";
    private static final String LIST = "{\"callers\":{\"" + ONE + "\":[{\"server\":\"everything\",\"tool\":\"echo\"}],"
        + "\"" + TWO + "\":[]},\"folders\":{\"" + ONE + "\":[\"crew-a/crew/\"]}}";

    @TempDir
    Path dir;

    private static CallerScopes scopes(Path file) {
        var props = new McpGatewayProperties();
        props.getCallers().setFile(file == null ? "" : file.toString());
        return new CallerScopes(props, new ObjectMapper(), ADMIN, new FakeVerifier());
    }

    private Path write(String json) throws IOException {
        Path file = dir.resolve("callers.json");
        Files.writeString(file, json);
        return file;
    }

    private static HttpHeaders bearer(String token) {
        var headers = new HttpHeaders();
        headers.setBearerAuth(token);
        return headers;
    }

    private static int statusOf(CallerScopes scopes, HttpHeaders headers) {
        return assertThrows(Refusal.class, () -> scopes.admit(headers)).status();
    }

    @Test
    void aCallerHasOnlyItsOwnToolsOnTheServerItNamesAndItsOwnFolders() throws IOException {
        CallerScopes scopes = scopes(write(LIST));

        Caller one = scopes.admit(bearer(ONE));
        Caller two = scopes.admit(bearer(TWO));

        assertEquals(ONE, one.subject());
        assertEquals(Set.of("crew-a/crew/"), one.folders());
        assertFalse(one.operator());
        assertTrue(one.scope().allows(SERVER, TOOL));
        assertFalse(one.scope().allows(SERVER, "get-env"), "another tool of the same server");
        assertFalse(one.scope().allows("other", TOOL), "the same tool name on another server");
        assertFalse(two.scope().allows(SERVER, TOOL), "a caller with no tool");
        assertTrue(two.folders().isEmpty());
        assertFalse(one.scope().isUnrestricted());
    }

    @Test
    void aRequestWithoutATokenIsNotIdentified() throws IOException {
        CallerScopes scopes = scopes(write(LIST));

        assertEquals(401, statusOf(scopes, new HttpHeaders()));
        var basic = new HttpHeaders();
        basic.set(HttpHeaders.AUTHORIZATION, "Basic abc");
        assertEquals(401, statusOf(scopes, basic));
        var empty = new HttpHeaders();
        empty.set(HttpHeaders.AUTHORIZATION, "Bearer   ");
        assertEquals(401, statusOf(scopes, empty));
        assertEquals(401, statusOf(scopes, bearer("not-a-token-of-anyone")));
    }

    @Test
    void theCallerHeaderNeverConfersIdentity() throws IOException {
        var headers = new HttpHeaders();
        headers.set("x-kubemoot-caller", ONE);

        assertEquals(401, statusOf(scopes(write(LIST)), headers));
    }

    @Test
    void anAccountThatIsNotACallerIsRefusedWithoutNamingTheToken() throws IOException {
        CallerScopes scopes = scopes(write(LIST));

        Refusal refusal = assertThrows(Refusal.class, () -> scopes.admit(bearer(STRANGER)));

        assertEquals(403, refusal.status());
        assertTrue(refusal.getMessage().contains("is not a caller"), refusal.getMessage());
    }

    @Test
    void theDefaultAccountIsToldToUseTheCrewsAgentAccount() throws IOException {
        CallerScopes scopes = scopes(write(LIST));

        Refusal refusal = assertThrows(Refusal.class,
            () -> scopes.admit(bearer("system:serviceaccount:crew-a:default")));

        assertEquals(403, refusal.status());
        assertTrue(refusal.getMessage().contains("<crew>-agents"), refusal.getMessage());
    }

    @Test
    void withNoUsableListNoAccountIsAdmitted() throws IOException {
        assertEquals(503, statusOf(scopes(null), bearer(ONE)));
        assertEquals(503, statusOf(scopes(dir.resolve("absent.json")), bearer(ONE)));
        assertEquals(503, statusOf(scopes(write("{not json")), bearer(ONE)));
        assertEquals(503, statusOf(scopes(write("{}")), bearer(ONE)));
    }

    @Test
    void aChangedListIsReadAgainWithoutARestart() throws IOException {
        Path file = write("{\"callers\":{}}");
        CallerScopes scopes = scopes(file);
        assertEquals(403, statusOf(scopes, bearer(ONE)));
        Files.writeString(file, LIST);
        Files.setLastModifiedTime(file, FileTime.from(Instant.now().plusSeconds(5)));
        assertTrue(scopes.admit(bearer(ONE)).scope().allows(SERVER, TOOL));
        Files.writeString(file, "{\"callers\":{}}");
        Files.setLastModifiedTime(file, FileTime.from(Instant.now().plusSeconds(10)));
        assertEquals(403, statusOf(scopes, bearer(ONE)), "a caller removed from the list");
    }

    @Test
    void theAdminTokenIsTheOperatorWithASubjectNoAccountCanCarry() throws IOException {
        Caller operator = scopes(null).admit(bearer(ADMIN));

        assertEquals(CallerScopes.OPERATOR_SUBJECT, operator.subject());
        assertTrue(operator.operator());
        assertTrue(operator.scope().isUnrestricted());
        assertTrue(CallerScopes.OPERATOR_SUBJECT.indexOf('\u0000') >= 0, "a NUL no Kubernetes name can carry");
    }

    @Test
    void onlyAnAccountListedUnderMetaToolsIsNarrowedToThoseItNames() throws IOException {
        String list = "{\"callers\":{\"" + ONE + "\":[],\"" + TWO + "\":[]},"
            + "\"metaTools\":{\"" + TWO + "\":[\"load_tools\"]}}";
        CallerScopes scopes = scopes(write(list));

        assertTrue(scopes.admit(bearer(ONE)).mayUseMeta("search_tools"));
        assertFalse(scopes.admit(bearer(TWO)).mayUseMeta("search_tools"));
        assertTrue(scopes.admit(bearer(TWO)).mayUseMeta("load_tools"));
        assertTrue(scopes.admit(bearer(ADMIN)).mayUseMeta("search_tools"));
    }

    @Test
    void anAccountDroppedFromTheListIsRefusedThoughItsTokenStillVerifies() throws IOException {
        Path file = write(LIST);
        CallerScopes scopes = scopes(file);
        assertEquals(ONE, scopes.admit(bearer(ONE)).subject());

        write("{\"callers\":{\"" + TWO + "\":[]}}");

        assertEquals(403, statusOf(scopes, bearer(ONE)));
    }

    /** The operator's tests hold the same bytes and digest: both sides must hash alike. */
    private static final String REVISION_FIXTURE =
        "{\"callers\":{\"system:serviceaccount:crew-a:agent-one\":[]}}";
    private static final String REVISION_FIXTURE_DIGEST =
        "1aaab4ac32dea78c048824efa7a8e51c8c87cc5cbe604f76a3d3bd4c67ad56b3";

    @Test
    void theHeldRevisionIsTheDigestOfTheMountedBytes() throws IOException {
        assertEquals(REVISION_FIXTURE_DIGEST, scopes(write(REVISION_FIXTURE)).heldRevision());
    }

    @Test
    void aGatewayWithNoUsableListHoldsNoRevision() throws IOException {
        assertEquals(CallerScopes.NO_REVISION, scopes(null).heldRevision());
        assertEquals(CallerScopes.NO_REVISION, scopes(dir.resolve("absent.json")).heldRevision());
        assertEquals(CallerScopes.NO_REVISION, scopes(write("{\"callers\":[]}")).heldRevision());
        assertEquals(CallerScopes.NO_REVISION, scopes(write("not json {")).heldRevision());
    }

    @Test
    void theRevisionFollowsAReloadedList() throws IOException {
        Path file = write(REVISION_FIXTURE);
        CallerScopes scopes = scopes(file);
        String first = scopes.heldRevision();

        write(LIST);
        Files.setLastModifiedTime(file, FileTime.from(Instant.now().plusSeconds(60)));

        assertFalse(first.equals(scopes.heldRevision()), "a changed list has another revision");
        Files.delete(file);
        assertEquals(CallerScopes.NO_REVISION, scopes.heldRevision());
    }
}
