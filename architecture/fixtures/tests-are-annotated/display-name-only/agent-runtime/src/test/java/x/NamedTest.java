package x;

import org.junit.jupiter.api.DisplayName;
import org.junit.jupiter.api.Test;

class NamedTest {

    @Test
    @DisplayName("works")
    void works_fine() {
    }

    @DisplayName("lost its test annotation")
    void lost_itsTest() {
    }
}
