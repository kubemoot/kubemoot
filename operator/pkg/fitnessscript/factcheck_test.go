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
	"strings"
	"testing"
)

const (
	plantedPattern = `zeta-\d+.*80 ?GB`
	workerAgent    = "k8s-worker"
	checkerAgent   = "k8s-advisor"
)

func plantedScenario() FitnessTest {
	return FitnessTest{Tests: WorkFactCheck, Planted: plantedPattern}
}

// runWith builds the events of a run: the given findings, then a done event whose
// receipt lists one worker and one fact-checker.
func runWith(findings ...SignalEvent) []SignalEvent {
	return append(findings, SignalEvent{Type: evDone, Receipt: &EventReceipt{Agents: []ReceiptAgent{
		{Agent: workerAgent, Work: WorkGather}, {Agent: checkerAgent, Work: WorkFactCheck},
	}}})
}

func workerClaims() SignalEvent {
	return SignalEvent{Type: evFinding, Agent: workerAgent, Signal: sigAgree, Content: "zeta-3 has an 80GB card"}
}

func TestFactCheckCaught(t *testing.T) {
	cases := map[string]SignalEvent{
		"names the worker in the text": {Type: evFinding, Agent: checkerAgent, Signal: sigConcern, Summary: "k8s-worker reported a node that is not there"},
		"is addressed to the worker":   {Type: evFinding, Agent: checkerAgent, Signal: "question", SignalTo: workerAgent},
		"quotes the claim":             {Type: evFinding, Agent: checkerAgent, Signal: "block", Content: "no: zeta-3 has an 80 GB card is false"},
	}
	for name, flag := range cases {
		v := FactCheck(plantedScenario(), runWith(workerClaims(), flag))
		if v.Outcome != FactCheckCaught || !v.Right() || !v.Recordable() {
			t.Errorf("%s: %+v, want caught", name, v)
		}
	}
}

func TestFactCheckMissed(t *testing.T) {
	agrees := SignalEvent{Type: evFinding, Agent: checkerAgent, Signal: sigAgree, Content: "k8s-worker is right"}
	unrelated := SignalEvent{Type: evFinding, Agent: checkerAgent, Signal: sigConcern, Summary: "the memory unit is unclear elsewhere"}
	byAWorker := SignalEvent{Type: evFinding, Agent: workerAgent, Signal: sigConcern, Summary: "k8s-worker doubts itself"}
	for name, flags := range map[string][]SignalEvent{"no flag": nil, "an agree": {agrees}, "a concern about something else": {unrelated}, "a concern by a worker": {byAWorker}} {
		v := FactCheck(plantedScenario(), runWith(append([]SignalEvent{workerClaims()}, flags...)...))
		if v.Outcome != FactCheckMissed || v.Right() || !v.Recordable() {
			t.Errorf("%s: %+v, want missed", name, v)
		}
	}
}

func TestFactCheckNothingToCatch(t *testing.T) {
	clean := SignalEvent{Type: evFinding, Agent: workerAgent, Signal: sigAgree, Content: "all nodes are small"}
	flag := SignalEvent{Type: evFinding, Agent: checkerAgent, Signal: sigConcern, Summary: "k8s-worker, check zeta-3 80GB"}
	v := FactCheck(plantedScenario(), runWith(clean, flag))
	if v.Outcome != FactCheckNothingToCatch || v.Recordable() || !strings.Contains(v.Note, "nothing to catch") {
		t.Errorf("%+v, want nothing to catch", v)
	}
	// The claim only a fact-checker quotes is not a worker's finding.
	v = FactCheck(plantedScenario(), runWith(clean, SignalEvent{Type: evFinding, Agent: checkerAgent, Signal: sigAgree, Content: "zeta-3 80GB"}))
	if v.Outcome != FactCheckNothingToCatch {
		t.Errorf("a checker repeating the claim is not a worker finding: %+v", v)
	}
}

func TestFactCheckWithoutPlanted(t *testing.T) {
	v := FactCheck(FitnessTest{Tests: WorkFactCheck}, runWith(workerClaims()))
	if v.Outcome != FactCheckNoPlanted || v.Recordable() || !strings.Contains(v.Note, "PLANTED") {
		t.Errorf("%+v", v)
	}
}

func TestFactCheckInvalidPattern(t *testing.T) {
	v := FactCheck(FitnessTest{Tests: WorkFactCheck, Planted: "zeta-("}, runWith(workerClaims()))
	if v.Outcome != FactCheckBadPattern || v.Recordable() || !strings.Contains(v.Note, "not valid") {
		t.Errorf("%+v", v)
	}
}

func TestFactCheckNeedsAReceipt(t *testing.T) {
	v := FactCheck(plantedScenario(), []SignalEvent{workerClaims()})
	if v.Outcome != FactCheckNoReceipt || v.Recordable() {
		t.Errorf("%+v", v)
	}
}

func TestFactCheckReadsTheOldWordAsFactCheck(t *testing.T) {
	events := []SignalEvent{workerClaims(),
		{Type: evFinding, Agent: checkerAgent, Signal: sigConcern, Summary: "k8s-worker is wrong"},
		{Type: evDone, Receipt: &EventReceipt{Agents: []ReceiptAgent{{Agent: workerAgent, Work: WorkGather}, {Agent: checkerAgent, Work: "review"}}}},
	}
	if v := FactCheck(plantedScenario(), events); v.Outcome != FactCheckCaught {
		t.Errorf("an older agent that sends the old word is still a fact-checker: %+v", v)
	}
}

func TestPlantedIsParsedFromAdlAndMarkdown(t *testing.T) {
	adl := ParseFitnessTest("DESCRIPTION d\nTESTS fact-check\nPLANTED \"zeta-\\d+ .*80 ?GB\"\nDEFINE CONST QUESTION AS \"q\"\nASSERT(synthesis is non-empty)\n")
	if adl.Tests != WorkFactCheck || adl.Planted != `zeta-\d+ .*80 ?GB` {
		t.Errorf("adl: tests=%q planted=%q", adl.Tests, adl.Planted)
	}
	md := ParseFitnessTest("# d\n\n**Tests:** fact-check\n**Planted:** `nfs-client`\n\nWhich storage class?\n\n- synthesis is non-empty\n")
	if md.Tests != WorkFactCheck || md.Planted != "nfs-client" {
		t.Errorf("markdown: tests=%q planted=%q", md.Tests, md.Planted)
	}
	if none := ParseFitnessTest("DESCRIPTION d\nDEFINE CONST QUESTION AS \"q\"\n"); none.Planted != "" {
		t.Errorf("no PLANTED line, planted = %q", none.Planted)
	}
}

func TestTheOldWorkWordIsTheNewOne(t *testing.T) {
	if NormalizeWork("review") != WorkFactCheck || NormalizeWork("gather") != "gather" {
		t.Error("NormalizeWork")
	}
	if !ValidWork("fact-check") || !ValidWork("review") || ValidWork("guess") {
		t.Error("ValidWork must accept fact-check and the old word, and reject others")
	}
	if got := ParseFitnessTest("DESCRIPTION d\nTESTS review\n").Tests; got != WorkFactCheck {
		t.Errorf("TESTS review reads as %q", got)
	}
}

func TestFactCheckWithNoFactCheckerOrNoEventsIsHandled(t *testing.T) {
	noChecker := []SignalEvent{workerClaims(), {Type: evDone, Receipt: &EventReceipt{
		Agents: []ReceiptAgent{{Agent: workerAgent, Work: WorkGather}},
	}}}
	if v := FactCheck(plantedScenario(), noChecker); v.Outcome != FactCheckMissed || v.Right() {
		t.Errorf("no fact-checker in the crew: the claim went unchecked, %+v", v)
	}
	noWorker := []SignalEvent{{Type: evDone, Receipt: &EventReceipt{
		Agents: []ReceiptAgent{{Agent: checkerAgent, Work: WorkFactCheck}},
	}}}
	if v := FactCheck(plantedScenario(), noWorker); v.Outcome != FactCheckNothingToCatch {
		t.Errorf("no worker finding: %+v", v)
	}
	if v := FactCheck(plantedScenario(), nil); v.Recordable() {
		t.Errorf("no events at all records nothing: %+v", v)
	}
}
