package fitnessscript

func EvaluateRunAssertion(a Assertion, s RunState) AssertionResult {
	if why := noAnswer(s); why != "" && a.Kind != KindPostReturns200 {
		return AssertionResult{Raw: a.Raw, Passed: false, Message: why}
	}
	return EvaluateAssertion(a, s)
}

func closedUnanswered(events []SignalEvent) bool {
	for _, ev := range events {
		if ev.Outcome == outcomeNoAnswer && !ev.NoData && ev.Type == "done" {
			return true
		}
	}
	return false
}

func noAnswer(s RunState) string {
	if closedUnanswered(s.Events) {
		return "no answer: the crew closed the turn as not answered"
	}
	return ""
}
