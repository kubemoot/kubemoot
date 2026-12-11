package ai.kubemoot.agent.memory;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTimeoutPreemptively;

import java.time.Duration;
import org.junit.jupiter.api.Test;

class MootStoreClientPathTest {

    @Test
    void trailingSlashesGoAndNothingElseDoes() {
        assertEquals("http://store:8080", MootStoreClient.withoutTrailingSlashes("http://store:8080/"));
        assertEquals("http://store:8080/a", MootStoreClient.withoutTrailingSlashes("http://store:8080/a///"));
        assertEquals("http://store/a//b", MootStoreClient.withoutTrailingSlashes("http://store/a//b"));
        assertEquals("", MootStoreClient.withoutTrailingSlashes("///"));
        assertEquals("", MootStoreClient.withoutTrailingSlashes(""));
    }

    @Test
    void aLongRunOfSlashesInsideTheTextIsScannedOnce() {
        String hostile = "/".repeat(300_000) + "x/";
        assertTimeoutPreemptively(Duration.ofSeconds(2),
                () -> assertEquals("/".repeat(300_000) + "x", MootStoreClient.withoutTrailingSlashes(hostile)));
    }
}
