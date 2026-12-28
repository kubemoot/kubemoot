package ai.kubemoot.agent.nats;

final class SignalVerdicts {
    record Finding(String text, String files, ToolOutcome tools, String beside) {
        Finding(String text, String files, ToolOutcome tools) {
            this(text, files, tools, "");
        }

        Finding(String text, String files) {
            this(text, files, null);
        }

        String contribution() {
            return DiscussionSubscriber.contribution(TurnContribution.join(beside, text), files);
        }

        /**
         * The verdict's statement, then what the agent wrote beside its call: what a verdict that stands for no
         * finding posts, so a report written with it is not lost.
         */
        String aside(String stated) {
            return DiscussionSubscriber.contribution(TurnContribution.leading(stated, beside), "");
        }

        /** The verdict's statement, then the finding: what a concern, a block or a question posts. */
        String after(String stated) {
            String said = TurnContribution.join(TurnContribution.unsaid(beside, stated), text);
            String body = said.isBlank() ? stated : stated + "\n\n" + said.strip();
            return DiscussionSubscriber.contribution(body, files);
        }
    }
}
