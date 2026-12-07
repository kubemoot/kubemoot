package api

import (
	"testing"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
	"github.com/kubemoot/kubemoot/moot-store/internal/workload"
)

const (
	crewAlpha = "alpha"
	crewBravo = "bravo"
)

// TestThePolicyMatrix pins who may do what. A change to the table must change
// this test, so a widened permission is a reviewed decision.
func TestThePolicyMatrix(t *testing.T) {
	agent := workload.Workload{Component: workload.AgentRuntime, Crew: crewAlpha}
	gateway := workload.Workload{Component: workload.Gateway}
	operator := workload.Workload{Component: workload.Operator}
	cases := []struct {
		w    workload.Workload
		op   operation
		crew string
		want bool
	}{
		{agent, opWriteCrew, crewAlpha, true}, {agent, opWriteCrew, crewBravo, false}, {agent, opWriteCrew, "", false},
		{agent, opRecallCrew, crewAlpha, true}, {agent, opRecallCrew, crewBravo, false},
		{agent, opPromote, crewAlpha, false}, {agent, opPromote, crewBravo, false},
		{agent, opWriteMoot, "", false}, {agent, opRecallMoot, "", true},
		{agent, opWriteTrial, crewAlpha, true}, {agent, opWriteTrial, crewBravo, false}, {agent, opWriteTrial, "", false},
		{agent, opRecallTrial, crewAlpha, true}, {agent, opRecallTrial, crewBravo, false}, {agent, opRecallTrial, "", false},
		{gateway, opWriteTrial, crewAlpha, false}, {gateway, opRecallTrial, crewAlpha, false},
		{operator, opWriteTrial, crewAlpha, false}, {operator, opRecallTrial, crewAlpha, false},
		{agent, opWritePerson, "", true}, {agent, opRecallPerson, "", true},
		{agent, opConversation, "", false}, {agent, opErase, "", false}, {agent, opAuditAppend, "", false},
		{agent, opAuditList, "", false}, {agent, opFitness, crewAlpha, false}, {agent, opReindex, "", false},
		{gateway, opConversation, "", true}, {gateway, opErase, "", true}, {gateway, opAuditAppend, "", true},
		{gateway, opAuditList, "", false}, {gateway, opRecallMoot, "", false}, {gateway, opWriteCrew, crewAlpha, false},
		{gateway, opPromote, crewAlpha, false}, {gateway, opFitness, crewAlpha, false},
		{operator, opFitness, crewAlpha, true}, {operator, opPromote, crewBravo, true}, {operator, opReindex, "", true},
		{operator, opAuditList, "", true}, {operator, opErase, "", true}, {operator, opConversation, "", false},
		{operator, opWriteCrew, crewAlpha, true}, {operator, opRecallMoot, "", false}, {operator, opWriteMoot, "", true},
		{operator, opDelete, crewAlpha, true}, {operator, opWritePerson, "", false}, {agent, opDelete, crewAlpha, false}, {gateway, opDelete, crewAlpha, false},
		{agent, opExport, "", false}, {agent, opExportPerson, "", false}, {agent, opEraseScope, "", false},
		{agent, opErasePerson, "", false},
		{gateway, opExport, "", true}, {gateway, opExportPerson, "", true}, {gateway, opEraseScope, "", true},
		{gateway, opErasePerson, "", true},
		{operator, opExport, "", true}, {operator, opExportPerson, "", false}, {operator, opEraseScope, "", true},
		{operator, opErasePerson, "", false},
		{workload.Workload{Component: "stranger"}, opCapabilities, "", false},
	}
	for _, c := range cases {
		if got := allowed(c.w, c.op, c.crew); got != c.want {
			t.Errorf("%s may %s on %q: got %v, want %v", c.w.Component, c.op, c.crew, got, c.want)
		}
	}
}

func TestScopeSelectsTheOperation(t *testing.T) {
	for ref, want := range map[store.ScopeRef][2]operation{
		{Scope: store.ScopeMoot}:              {opWriteMoot, opRecallMoot},
		{Scope: store.ScopeCrew, Ref: "a"}:    {opWriteCrew, opRecallCrew},
		{Scope: store.ScopePerson, Ref: "p"}:  {opWritePerson, opRecallPerson},
		{Scope: store.ScopeTrial, Ref: "a.f"}: {opWriteTrial, opRecallTrial},
		{Scope: "unknown"}:                    {opWriteMoot, opRecallMoot},
	} {
		if writeOp(ref) != want[0] || recallOp(ref) != want[1] {
			t.Errorf("%+v: %s %s", ref, writeOp(ref), recallOp(ref))
		}
	}
}

func TestScopeSelectsExportEraseAndCrew(t *testing.T) {
	person, moot := store.ScopeRef{Scope: store.ScopePerson, Ref: "p"}, store.ScopeRef{Scope: store.ScopeMoot}
	if exportOp(person) != opExportPerson || exportOp(moot) != opExport ||
		eraseScopeOp(person) != opErasePerson || eraseScopeOp(moot) != opEraseScope {
		t.Error("a person's export and erasure are the gateway's alone")
	}
	if crewOf(store.ScopeRef{Scope: store.ScopeCrew, Ref: "a"}) != "a" ||
		crewOf(store.ScopeRef{Scope: store.ScopePerson, Ref: "a"}) != "" {
		t.Error("only a crew scope names a crew")
	}
	if crewOf(store.ScopeRef{Scope: store.ScopeTrial, Ref: "a.fit-1"}) != "a" ||
		crewOf(store.ScopeRef{Scope: store.ScopeTrial, Ref: "fit-1"}) != "" {
		t.Error("a trial scope names its owner, and one with no owner names none")
	}
}
