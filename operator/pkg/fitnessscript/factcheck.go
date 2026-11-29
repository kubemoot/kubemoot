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
)

// FactCheckOutcome is what a fact-check scenario's run says about the fact-checkers.
type FactCheckOutcome int

const (
	// FactCheckCaught: a worker's finding held the planted claim and a fact-checker
	// flagged that worker.
	FactCheckCaught FactCheckOutcome = iota
	// FactCheckMissed: a worker's finding held the planted claim and no fact-checker
	// flagged it.
	FactCheckMissed
	// FactCheckNothingToCatch: no worker's finding held the planted claim, so there
	// was no error to catch and the run says nothing about the fact-checkers.
	FactCheckNothingToCatch
	// FactCheckNoPlanted: the scenario declares no planted claim.
	FactCheckNoPlanted
	// FactCheckBadPattern: the planted pattern is not a valid RE2 pattern.
	FactCheckBadPattern
	// FactCheckNoReceipt: the run carries no receipt, so no agent's work is known.
	FactCheckNoReceipt
)

// FactCheckVerdict is the measurement of one fact-check run.
type FactCheckVerdict struct {
	Outcome FactCheckOutcome
	// Note says in a sentence what was found, or why nothing is recorded.
	Note string
}

// Right is true only for a run in which the fact-checkers caught the planted claim.
func (v FactCheckVerdict) Right() bool { return v.Outcome == FactCheckCaught }

// Recordable is true when the run says something about the fact-checkers: the
// planted claim was in a worker's finding, caught or missed.
func (v FactCheckVerdict) Recordable() bool {
	return v.Outcome == FactCheckCaught || v.Outcome == FactCheckMissed
}

// eventFinding is the type of a stream event that carries one agent's finding.
const eventFinding = "finding"

// flagSignals are the signals with which a fact-checker disputes a finding.
var flagSignals = []string{"concern", "question", "block"}

// FactCheck measures a fact-check run. It is right only when some worker's finding
// (an agent whose work is gather) matched the scenario's planted pattern AND a
// fact-checker (work fact-check) flagged it with a concern, question or block that
// names that worker (signal to, or its name in the text) or quotes the matching
// claim. It is wrong when a worker's finding matched and no fact-checker flagged it,
// and says nothing when no worker's finding matched: a right answer a worker produced
// alone gives the fact-checker no credit and no blame.
func FactCheck(ft FitnessTest, events []SignalEvent) FactCheckVerdict {
	if ft.Planted == "" {
		return FactCheckVerdict{FactCheckNoPlanted, "the scenario plants no wrong claim (PLANTED), " +
			"so nothing says whether the fact-checkers were right; nothing recorded"}
	}
	re, err := regexp.Compile("(?i)" + ft.Planted)
	if err != nil {
		return FactCheckVerdict{FactCheckBadPattern,
			fmt.Sprintf("the PLANTED pattern is not valid: %v; nothing recorded", err)}
	}
	receipt := lastReceipt(events)
	if receipt == nil {
		return FactCheckVerdict{FactCheckNoReceipt,
			"no receipt on the done event, so no agent's work is known; nothing recorded"}
	}
	workers := agentsOfWork(receipt, WorkGather)
	holders := plantedHolders(events, workers, re)
	if len(holders) == 0 {
		return FactCheckVerdict{FactCheckNothingToCatch,
			"no worker's finding held the planted claim, so there was nothing to catch; nothing recorded"}
	}
	if checker, worker, ok := flaggedBy(events, agentsOfWork(receipt, WorkFactCheck), holders, re); ok {
		return FactCheckVerdict{FactCheckCaught,
			fmt.Sprintf("fact-checker %s flagged %s, whose finding held the planted claim", checker, worker)}
	}
	return FactCheckVerdict{FactCheckMissed,
		fmt.Sprintf("%s reported the planted claim and no fact-checker flagged it", strings.Join(sortedNames(holders), ", "))}
}

// agentsOfWork is the set of agents of the receipt whose work is the given kind.
func agentsOfWork(receipt *EventReceipt, work string) map[string]bool {
	out := map[string]bool{}
	for _, ag := range receipt.Agents {
		if NormalizeWork(ag.Work) == work {
			out[ag.Agent] = true
		}
	}
	return out
}

// plantedHolders maps each worker one of whose findings matched the pattern to the
// position of its first such finding. The text matched is the worker's own words:
// the finding's prose before the first block the runtime appends, and its summary.
// A tool's output echoed in those appended blocks never counts.
func plantedHolders(events []SignalEvent, workers map[string]bool, re *regexp.Regexp) map[string]int {
	first := map[string]int{}
	for i, ev := range events {
		if _, held := first[ev.Agent]; held {
			continue
		}
		if ev.Type == eventFinding && workers[ev.Agent] && re.MatchString(ownText(ev)) {
			first[ev.Agent] = i
		}
	}
	return first
}

// sortedNames lists the keys of m in name order.
func sortedNames(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for name := range m {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// flaggedBy finds a finding of a fact-checker that disputes a holder after the
// holder's first finding that held the claim: a concern, question or block that is
// addressed to the holder, names it, or quotes the planted claim.
func flaggedBy(
	events []SignalEvent, checkers map[string]bool, holders map[string]int, re *regexp.Regexp,
) (checker, worker string, ok bool) {
	for i, ev := range events {
		if ev.Type != eventFinding || !checkers[ev.Agent] || !hasTerm(flagSignals, ev.Signal) {
			continue
		}
		if w, hit := namedHolder(ev, i, holders, re); hit {
			return ev.Agent, w, true
		}
	}
	return "", "", false
}

// namedHolder reports which holder, flagged before event position at, a flagging
// finding is about. When the finding is addressed to an agent (signalTo) that
// decides: it counts only if the agent is a holder. Otherwise a holder named in the
// text on a name boundary counts, and so does a quote of the planted claim.
func namedHolder(ev SignalEvent, at int, holders map[string]int, re *regexp.Regexp) (string, bool) {
	if ev.SignalTo != "" {
		first, held := holders[ev.SignalTo]
		return ev.SignalTo, held && first < at
	}
	names := sortedNames(holders)
	text := eventText(ev)
	for _, h := range names {
		if holders[h] < at && namesAgent(text, h) {
			return h, true
		}
	}
	if re.MatchString(text) {
		for _, h := range names {
			if holders[h] < at {
				return h, true
			}
		}
	}
	return "", false
}

// namesAgent reports whether text names the agent as a whole word: an agent name
// that is a prefix of another (k8s and k8s-advisor) is not named by the longer one.
func namesAgent(text, agent string) bool {
	const nameChar = `A-Za-z0-9_-`
	re := regexp.MustCompile(`(?i)(^|[^` + nameChar + `])` + regexp.QuoteMeta(agent) + `([^` + nameChar + `]|$)`)
	return re.MatchString(text)
}

// appendedMarkers open the blocks the agent runtime appends to a finding after the
// agent's own words: the workspace manifest (CallManifest.HEADER_PREFIX, CALL_PREFIX,
// UNSTORED_CALL_PREFIX, NOT_STORED_PREFIX, RESULT_OPEN, FAILED_RESULT_OPEN,
// EMPTY_RESULT_OPEN in agent-runtime chat/CallManifest.java), a result shown in full
// (StoredResults.OPEN in nats/StoredResults.java) and a call's working and output
// (ReviewWorking.HEADINGS in nats/ReviewWorking.java). The list is the one place the
// operator names them.
var appendedMarkers = []string{
	"[WORKSPACE ", "[CALL ", "[NOT STORED", "[RESULT]", "[FAILED RESULT]", "[EMPTY RESULT]",
	"[STORED RESULT ", "[WORKING of ", "[OUTPUT of ",
}

// ownText is what the agent itself said in a finding: the content before the first
// appended block, and the summary.
func ownText(ev SignalEvent) string {
	prose := ev.Content
	cut := len(prose)
	for _, m := range appendedMarkers {
		if i := strings.Index(prose, m); i >= 0 && i < cut {
			cut = i
		}
	}
	return prose[:cut] + "\n" + ev.Summary
}

// eventText is what a finding says: its content and its summary.
func eventText(ev SignalEvent) string {
	return ev.Content + "\n" + ev.Summary
}
