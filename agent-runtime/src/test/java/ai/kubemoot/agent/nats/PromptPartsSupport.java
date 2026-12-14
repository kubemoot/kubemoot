package ai.kubemoot.agent.nats;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;

/** Helpers the prompt-order tests share: the common prefix of two prompts and a prompt's lines as a multiset. */
final class PromptPartsSupport {

    private PromptPartsSupport() {
    }

    /** The longest text both prompts begin with. */
    static String commonPrefix(String a, String b) {
        int n = Math.min(a.length(), b.length());
        int i = 0;
        while (i < n && a.charAt(i) == b.charAt(i)) {
            i++;
        }
        return a.substring(0, i);
    }

    /** The prompt's lines in sorted order: two prompts hold the same parts when these are equal. */
    static List<String> sortedLines(String prompt) {
        var lines = new ArrayList<>(Arrays.asList(prompt.split("\n", -1)));
        Collections.sort(lines);
        return lines;
    }
}
