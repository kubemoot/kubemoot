package x;

import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.ValueSource;

class BlameTest {

    @ParameterizedTest
    @ValueSource(strings = {
        "the error text number 1",
        "the error text number 2",
        "the error text number 3",
        "the error text number 4",
        "the error text number 5",
        "the error text number 6",
        "the error text number 7",
        "the error text number 8",
        "the error text number 9",
        "the error text number 10",
        "the error text number 11",
        "the error text number 12",
        "the error text number 13",
        "the error text number 14",
        "the error text number 15",
        "the error text number 16",
        "the error text number 17",
        "the error text number 18",
        "the error text number 19",
        "the error text number 20",
        "the error text number 21",
        "the error text number 22",
        "the error text number 23",
        "the error text number 24",
        "the last error text"
    })
    void realErrorStrings_areBlamedOnTheModel(String text) {
    }

    @Test
    void plain_works() {
    }
}
