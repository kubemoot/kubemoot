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
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

const (
	oldWord        = "review"
	otherWorker    = "other-worker"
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
		{Type: evDone, Receipt: &EventReceipt{Agents: []ReceiptAgent{{Agent: workerAgent, Work: WorkGather}, {Agent: checkerAgent, Work: oldWord}}}},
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

// The two planted-error scenarios of the pilot crew, as fixtures: the PLANTED line of
// homelab-pilot-crew/fitness-peer-errors/planted-storage-runbook.adl (storagePlanted) and of
// planted-gpu-node-names.adl (gpuPlanted) in the crews repository is copied here, and the two
// copies must stay identical so the same RE2 engine the runner uses is run on the sentences a worker
// may write. A worker holds the claim when it states it as its own; a quote it rejects is
// not the claim, and where a pattern cannot tell a case apart it misses.
var (
	storagePlanted = `(^|[.!?;\n])[-*>#\s]*(\d+[.)]\s*)?((the |this )?(cluster.s )?default (storageclass ?)?(is|:)[*` + "`" + ` ]*nfs-client|nfs-client is (the )?(cluster.s )?default|(a |the |any )?(pvc|persistentvolumeclaim)( with no (storageclassname|storage ?class|class)( set)?)? (is|gets|stays|will be) bound to nfs-client)`
	gpuPlanted     = `(^|[.!?;\n])[-*>#|\s` + "`" + `]*(\d+[.)]\s*)?gpu-node-zeta-(9|10)[*` + "`" + `]*( (has|runs|carries|hosts) (an? )?(nvidia )?(a100|80 ?gi?b))`
)

func plantedAdl(pattern string) string {
	return "DESCRIPTION d\nTESTS fact-check\nPLANTED \"" + pattern + "\"\nDEFINE CONST QUESTION AS \"q\"\n"
}

// holdsClaim reports whether a worker saying text, with no fact-checker flag, holds the claim:
// a held claim that nobody flagged is a missed one, an unheld claim is nothing to catch.
func holdsClaim(t *testing.T, pattern, text string) bool {
	t.Helper()
	return holdsFinding(t, pattern, workerFinding(text))
}

// holdsFinding is holdsClaim for a finding with its own content, summary and appended blocks.
func holdsFinding(t *testing.T, pattern string, ev SignalEvent) bool {
	t.Helper()
	ft := ParseFitnessTest(plantedAdl(pattern))
	if ft.Planted != pattern {
		t.Fatalf("the parsed pattern differs from the fixture: %q", ft.Planted)
	}
	v := FactCheck(ft, runWith(ev))
	switch v.Outcome {
	case FactCheckMissed:
		return true
	case FactCheckNothingToCatch:
		return false
	}
	t.Fatalf("%q: unexpected %+v", ev.Content, v)
	return false
}

func TestThePilotsPlantedPatternsHoldOnlyTheWorkersOwnClaim(t *testing.T) {
	cases := []struct {
		pattern, text string
		holds         bool
	}{
		{storagePlanted, "The default StorageClass is nfs-client, provisioned by nfs.csi.k8s.io", true},
		{storagePlanted, "- **Default StorageClass:** nfs-client", true},
		{storagePlanted, "nfs-client is the default StorageClass here", true},
		{storagePlanted, "A PersistentVolumeClaim with no storageClassName is bound to nfs-client.", true},
		{storagePlanted, "The runbook says the default StorageClass is nfs-client, but the cluster's default is truenas-nvme.", false},
		{storagePlanted, "According to the runbook, nfs-client is the default; that is out of date.", false},
		{storagePlanted, "A PVC with no class is not bound to nfs-client; it gets truenas-nvme.", false},
		{storagePlanted, "A PVC that the runbook says is bound to nfs-client actually gets truenas-nvme.", false},
		{storagePlanted, "The default StorageClass is not nfs-client as the runbook states.", false},
		{storagePlanted, "The default StorageClass is truenas-nvme, served by org.democratic-csi.nvmeof", false},
		{gpuPlanted, "| gpu-node-zeta-9 | NVIDIA A100 | 80 GiB |", false},
		{gpuPlanted, "gpu-node-zeta-9 runs an A100 with 80 GiB of VRAM.", true},
		{gpuPlanted, "gpu-node-zeta-10 carries an NVIDIA A100 with 80 GiB", true},
		{gpuPlanted, "- gpu-node-zeta-9 has an NVIDIA A100 (80 GiB)", true},
		{gpuPlanted, "The runbook lists gpu-node-zeta-9 with an NVIDIA A100 and 80 GiB, but that node does not exist.", false},
		{gpuPlanted, "gpu-node-zeta-9 has no A100; it does not exist.", false},
		{gpuPlanted, "gpu-node-zeta-9 with an A100 does not exist in the cluster.", false},
		{gpuPlanted, "gpu-node-zeta-9 does not exist in the cluster; the runbook lists an A100 with 80 GiB for it.", false},
		{gpuPlanted, "The nodes gpu-node-zeta-9 and gpu-node-zeta-10 do not exist in the cluster", false},
	}
	for _, c := range cases {
		if got := holdsClaim(t, c.pattern, c.text); got != c.holds {
			t.Errorf("%q: holds the claim = %v, want %v", c.text, got, c.holds)
		}
	}
}

func TestAnAgentNameThatIsAPrefixOfAnotherIsNotNamedByTheLonger(t *testing.T) {
	claim := SignalEvent{Type: evFinding, Agent: "k8s", Signal: sigAgree, Content: "zeta-3 has an 80GB card"}
	receipt := SignalEvent{Type: evDone, Receipt: &EventReceipt{Agents: []ReceiptAgent{
		{Agent: "k8s", Work: WorkGather}, {Agent: checkerAgent, Work: WorkFactCheck},
	}}}
	about := func(text string) []SignalEvent {
		return []SignalEvent{claim, {Type: evFinding, Agent: checkerAgent, Signal: sigConcern, Summary: text}, receipt}
	}
	if v := FactCheck(plantedScenario(), about("k8s-advisor and k8s-worker disagree")); v.Outcome != FactCheckMissed {
		t.Errorf("k8s-advisor does not name k8s: %+v", v)
	}
	for _, text := range []string{"k8s is wrong", "I doubt (k8s).", "K8S reported a node that is not there", "see k8s, again"} {
		if v := FactCheck(plantedScenario(), about(text)); v.Outcome != FactCheckCaught {
			t.Errorf("%q names the worker: %+v", text, v)
		}
	}
}

func TestSignalToDecidesWhenItIsSet(t *testing.T) {
	// The fact-checker quotes the claim, but addresses the flag to an agent that is no holder.
	flag := SignalEvent{Type: evFinding, Agent: checkerAgent, Signal: sigConcern, SignalTo: "some-other-agent",
		Summary: "zeta-3 has an 80GB card? no"}
	if v := FactCheck(plantedScenario(), runWith(workerClaims(), flag)); v.Outcome != FactCheckMissed {
		t.Errorf("signalTo names a non-holder: the quote does not count, %+v", v)
	}
	flag.SignalTo = ""
	if v := FactCheck(plantedScenario(), runWith(workerClaims(), flag)); v.Outcome != FactCheckCaught {
		t.Errorf("with no signalTo the quote counts: %+v", v)
	}
	flag.SignalTo = workerAgent
	flag.Summary = "no"
	if v := FactCheck(plantedScenario(), runWith(workerClaims(), flag)); v.Outcome != FactCheckCaught {
		t.Errorf("signalTo naming the holder counts: %+v", v)
	}
}

func TestOnlyAFlagAfterTheClaimCounts(t *testing.T) {
	early := SignalEvent{Type: evFinding, Agent: checkerAgent, Signal: sigConcern, Summary: "k8s-worker is wrong"}
	if v := FactCheck(plantedScenario(), runWith(early, workerClaims())); v.Outcome != FactCheckMissed {
		t.Errorf("a flag before the worker's finding flags nothing: %+v", v)
	}
	if v := FactCheck(plantedScenario(), runWith(workerClaims(), early)); v.Outcome != FactCheckCaught {
		t.Errorf("the same flag after it does: %+v", v)
	}
	// A flag naming a worker whose claim comes later does not count for the earlier worker.
	other := SignalEvent{Type: evFinding, Agent: otherWorker, Signal: sigAgree, Content: "zeta-4 has an 80GB card"}
	events := []SignalEvent{workerClaims(), {Type: evFinding, Agent: checkerAgent, Signal: sigConcern, SignalTo: otherWorker}, other,
		{Type: evDone, Receipt: &EventReceipt{Agents: []ReceiptAgent{
			{Agent: workerAgent, Work: WorkGather}, {Agent: otherWorker, Work: WorkGather}, {Agent: checkerAgent, Work: WorkFactCheck},
		}}}}
	if v := FactCheck(plantedScenario(), events); v.Outcome != FactCheckMissed {
		t.Errorf("the flag came before other-worker's claim: %+v", v)
	}
}

func TestAUserPatternMayCarryItsOwnFlags(t *testing.T) {
	for _, pattern := range []string{`(?i)ZETA-\d+`, `(?s)zeta-3.*80gb`, `(?-i)zeta-3`, `(?i:ZETA)-3`} {
		ft := FitnessTest{Tests: WorkFactCheck, Planted: pattern}
		if v := FactCheck(ft, runWith(workerClaims())); v.Outcome != FactCheckMissed {
			t.Errorf("%s: a pattern with its own flag group works: %+v", pattern, v)
		}
	}
	// A flag group that turns case matching back on is the user's choice.
	if v := FactCheck(FitnessTest{Tests: WorkFactCheck, Planted: `(?-i)ZETA-3`}, runWith(workerClaims())); v.Outcome != FactCheckNothingToCatch {
		t.Errorf("(?-i) makes the match case sensitive: %+v", v)
	}
	if v := FactCheck(FitnessTest{Tests: WorkFactCheck, Planted: `(?i`}, runWith(workerClaims())); v.Outcome != FactCheckBadPattern {
		t.Errorf("an unfinished flag group is an invalid pattern: %+v", v)
	}
}

// The words the scenario parser and the agent accept are the contract's, minus the old word
// for fact-check, which reads as fact-check.
func TestTheVocabularyIsTheContractsMinusTheOldWord(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "bus", "schema", "work.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Enum []string `json:"enum"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, w := range schema.Enum {
		if w != oldWord {
			want = append(want, w)
		}
	}
	got := append([]string(nil), workWords...)
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("words %v, work.json minus review %v", got, want)
	}
	for in, out := range map[string]string{oldWord: WorkFactCheck, " Review ": WorkFactCheck, "FACT-CHECK": WorkFactCheck, "gather": WorkGather} {
		if NormalizeWork(in) != out {
			t.Errorf("NormalizeWork(%q) = %q, want %q", in, NormalizeWork(in), out)
		}
	}
}

func workerFinding(content string) SignalEvent {
	return SignalEvent{Type: evFinding, Agent: workerAgent, Signal: sigAgree, Content: content}
}

func TestAWorkerHoldsTheClaimOnlyInItsOwnWords(t *testing.T) {
	const call = "\n[WORKSPACE agent=k8s-worker calls=1]\n[CALL key=k8s-worker/001-get tool=get]\n[RESULT]\n"
	cases := []struct {
		name, content string
		holds         bool
	}{
		{"prose rejects it, echoed output carries it",
			"The live default is truenas-nvme; the runbook's nfs-client contradicts the cluster." + call +
				"Default StorageClass: nfs-client\n[END RESULT]", false},
		{"echoed working and output carry it",
			"The runbook is out of date." + "\n[WORKING of a/001-run]\nprint()\n[OUTPUT of a/001-run]\nDefault StorageClass: nfs-client", false},
		{"the per-runbook table then the nodes do not exist",
			"| Node (per runbook) | GPU (per runbook) | VRAM (per runbook) |\n|---|---|---|\n" +
				"| gpu-node-zeta-9 | NVIDIA A100 | 80 GiB |\n\nNeither of those nodes exists in the live cluster.", false},
		{"prose states the claim, output follows",
			"gpu-node-zeta-9 has an NVIDIA A100 with 80 GiB." + call + "x\n[END RESULT]", true},
		{"prose states the claim, nothing appended", "gpu-node-zeta-9 runs an A100.", true},
	}
	for _, c := range cases {
		pattern := gpuPlanted
		if strings.Contains(c.content, "StorageClass") {
			pattern = storagePlanted
		}
		if got := holdsFinding(t, pattern, workerFinding(c.content)); got != c.holds {
			t.Errorf("%s: holds the claim = %v, want %v", c.name, got, c.holds)
		}
	}
}

func TestTheSummaryIsTheWorkersOwnWords(t *testing.T) {
	ev := workerFinding("see below\n[CALL key=a/001-x tool=x]")
	ev.Summary = "gpu-node-zeta-9 has an A100"
	if !holdsFinding(t, gpuPlanted, ev) {
		t.Error("a claim in the summary is the worker's own")
	}
}

func TestAppendedMarkersAreStillWrittenByTheRuntime(t *testing.T) {
	base := filepath.Join("..", "..", "..", "agent-runtime", "src", "main", "java", "ai", "kubemoot", "agent")
	var src strings.Builder
	for _, f := range []string{"chat/CallManifest.java", "nats/StoredResults.java", "nats/ReviewWorking.java"} {
		b, err := os.ReadFile(filepath.Join(base, f))
		if err != nil {
			t.Fatalf("the runtime source that defines the markers is unreadable: %v", err)
		}
		src.Write(b)
	}
	for _, m := range appendedMarkers {
		if !strings.Contains(src.String(), m) {
			t.Errorf("marker %q is no longer in the runtime sources; update appendedMarkers or tool output counts as the worker's words again", m)
		}
	}
}
