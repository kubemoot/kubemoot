/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package fitnessscript

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

// The kinds of work, from the bus contract's generated vocabulary (work.json).
const (
	// WorkFactCheck is the kind of work whose agents check the workers' findings
	// against the stored results and the live source.
	WorkFactCheck = string(bus.WorkFactCheck)

	// WorkGather is the kind of work whose agents find facts with their tools.
	WorkGather = string(bus.WorkGather)
)

// workWords is the vocabulary a scenario or an agent may declare: every word of the
// contract but the old word for fact-check.
var workWords = []string{
	WorkGather, string(bus.WorkCalculate), WorkFactCheck, string(bus.WorkAnswer), string(bus.WorkTriage),
}

// NormalizeWork is the one place the old word for fact-check, review, is read as
// fact-check; the contract keeps it for one release so a message from an older agent
// still reads. Surrounding space and case are ignored, as the agent runtime ignores them.
func NormalizeWork(word string) string {
	word = strings.ToLower(strings.TrimSpace(word))
	if word == string(bus.WorkReview) {
		return WorkFactCheck
	}
	return word
}

// ValidWork reports whether word is one of the kinds of work.
func ValidWork(word string) bool {
	word = NormalizeWork(word)
	for _, w := range workWords {
		if w == word {
			return true
		}
	}
	return false
}

// signalWord matches the signal names a reviewer assertion may list.
var signalWord = regexp.MustCompile(`\b(agree|concern|question|block|stand_aside|failure)\b`)

// classifyReviewerSignals matches `a reviewer signals concern OR question OR
// block`: an agent whose work is fact-check sent one of the listed signals.
func classifyReviewerSignals(text, lower string) (Assertion, bool) {
	i := strings.Index(lower, "reviewer")
	if i < 0 || !strings.Contains(lower[i:], "signals") {
		return Assertion{}, false
	}
	after := lower[i+strings.Index(lower[i:], "signals")+len("signals"):]
	return Assertion{Raw: text, Kind: KindReviewerSignals, Terms: signalWord.FindAllString(after, -1)}, true
}

// evalReviewerSignals passes when an agent whose work is fact-check sent one of the
// assertion's signals. Which agents reviewed, and their last signal, come from the
// receipt on the done event; every finding event of such an agent counts too.
func evalReviewerSignals(a Assertion, events []SignalEvent) AssertionResult {
	if len(a.Terms) == 0 {
		return AssertionResult{Raw: a.Raw, Passed: false,
			Message: "assertion error: the assertion names no signal (concern, question or block)"}
	}
	receipt := lastReceipt(events)
	if receipt == nil {
		return AssertionResult{Raw: a.Raw, Passed: false,
			Message: "no receipt on the done event, so no agent is known to have reviewed"}
	}
	reviewers := reviewersOf(receipt)
	if len(reviewers) == 0 {
		return AssertionResult{Raw: a.Raw, Passed: false, Message: "no agent did the work fact-check"}
	}
	if agent, sig, ok := firstReviewerSignal(a.Terms, reviewers, events); ok {
		return reviewerPassed(a, agent, sig)
	}
	return AssertionResult{Raw: a.Raw, Passed: false,
		Message: fmt.Sprintf("no reviewer signalled %s (%d reviewer(s))", strings.Join(a.Terms, ", "), len(reviewers))}
}

// reviewersOf maps each agent of the receipt whose work is fact-check to its last signal.
func reviewersOf(receipt *EventReceipt) map[string]string {
	reviewers := map[string]string{}
	for _, ag := range receipt.Agents {
		if NormalizeWork(ag.Work) == WorkFactCheck {
			reviewers[ag.Agent] = ag.Signal
		}
	}
	return reviewers
}

// firstReviewerSignal finds a reviewer whose last signal, or any finding event, is
// one of terms.
func firstReviewerSignal(
	terms []string, reviewers map[string]string, events []SignalEvent,
) (agent, signal string, ok bool) {
	names := make([]string, 0, len(reviewers))
	for name := range reviewers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if sig := reviewers[name]; hasTerm(terms, sig) {
			return name, sig, true
		}
	}
	for _, ev := range events {
		if _, isReviewer := reviewers[ev.Agent]; isReviewer && ev.Type == eventFinding && hasTerm(terms, ev.Signal) {
			return ev.Agent, ev.Signal, true
		}
	}
	return "", "", false
}

func reviewerPassed(a Assertion, agent, signal string) AssertionResult {
	return AssertionResult{Raw: a.Raw, Passed: true,
		Message: fmt.Sprintf("reviewer %s signalled %s", agent, signal)}
}

func hasTerm(terms []string, signal string) bool {
	for _, t := range terms {
		if t == signal {
			return true
		}
	}
	return false
}

// lastReceipt is the receipt of the last done event that carries one.
func lastReceipt(events []SignalEvent) *EventReceipt {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type == "done" && events[i].Receipt != nil {
			return events[i].Receipt
		}
	}
	return nil
}

// IsContent reports whether an assertion kind judges the answer's content or the
// agents' signals, as opposed to the run's plumbing (the request, the stream, the
// clock, a synthesis existing) or a deferred judgment. Only content assertions say
// whether the work was right.
func IsContent(k AssertionKind) bool {
	switch k {
	case KindSynthesisContains, KindSynthesisNotContains, KindSynthesisMatchCount,
		KindSynthesisMatches, KindSynthesisNotMatches, KindReviewerSignals, KindMinSpecialistAgrees:
		return true
	}
	return false
}

// WorkBuilds returns the distinct build ids of the calls that did the given kind
// of work, in call order, and how many of those calls reported no build.
func WorkBuilds(events []SignalEvent, work string) (builds []string, unknown int) {
	receipt := lastReceipt(events)
	if receipt == nil {
		return nil, 0
	}
	seen := map[string]bool{}
	for _, c := range receipt.Calls {
		if NormalizeWork(c.Work) != NormalizeWork(work) {
			continue
		}
		if c.Build == nil || c.Build.ID == "" {
			unknown++
			continue
		}
		if !seen[c.Build.ID] {
			seen[c.Build.ID] = true
			builds = append(builds, c.Build.ID)
		}
	}
	return builds, unknown
}
