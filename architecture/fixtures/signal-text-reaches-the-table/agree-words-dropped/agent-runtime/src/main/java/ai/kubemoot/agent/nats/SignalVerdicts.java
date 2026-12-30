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
         * What an agree posts: the call's words ahead of the finding when the reply, the reason or the
         * evidence holds a finding. A statement alone is the verdict, not a finding, and posts nothing of it.
         */
        String agreed(SignalCall call) {
            boolean found = Stream.of(TurnContribution.join(beside, text), call.reason(), call.evidence())
                    .anyMatch(DiscussionFacts::wroteFindings);
            return found ? after(call.stated()) : contribution();
        }

        /**
         * The verdict's statement, then what the agent wrote beside its call: what a verdict that stands for no
         * finding posts, so a report written with it is not lost.
         */
        String aside(String stated) {
            return DiscussionSubscriber.contribution(TurnContribution.leading(TurnContribution.defused(stated), beside), "");
        }

        /** The verdict's statement, then the finding: what an agree, a concern, a block or a question posts. */
        String after(String words) {
            if (words.isEmpty()) {
                return contribution();
            }
            // the call's words are the model's own, so none may pose as a line of the runtime
            String stated = TurnContribution.defused(words);
            String said = TurnContribution.join(TurnContribution.unsaid(beside, stated), text);
            String body = said.isBlank() ? stated : stated + "\n\n" + said.strip();
            return DiscussionSubscriber.contribution(body, files);
        }
    }

    static {
        BY_EFFECT.put(SignalEffect.AGREE, (c, f) -> verdict(DiscussionSubscriber.SIGNAL_AGREE, f.contribution(), c));
        BY_EFFECT.put(SignalEffect.CONCERN, (c, f) -> verdict(DiscussionSubscriber.SIGNAL_CONCERN, f.after(c.stated()), c));
    }
}
