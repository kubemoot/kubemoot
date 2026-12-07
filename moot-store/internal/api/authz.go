package api

import (
	"github.com/kubemoot/kubemoot/moot-store/internal/store"
	"github.com/kubemoot/kubemoot/moot-store/internal/workload"
)

// access says how far a component's permission on an operation reaches.
type access int

// The zero value of access is no access: a component that a row does not list
// may not make the operation.
const (
	// ownCrew allows the operation only on the crew the caller is registered for.
	ownCrew access = iota + 1
	// anyTarget allows the operation on whatever it names.
	anyTarget
)

// operation names what a request does, finely enough that each has one row.
type operation string

const (
	opCapabilities operation = "capabilities"
	opConversation operation = "conversation"
	opWriteCrew    operation = "memory.write.crew"
	opWritePerson  operation = "memory.write.person"
	opWriteMoot    operation = "memory.write.moot"
	opWriteTrial   operation = "memory.write.trial"
	opRecallCrew   operation = "memory.recall.crew"
	opRecallPerson operation = "memory.recall.person"
	opRecallMoot   operation = "memory.recall.moot"
	opRecallTrial  operation = "memory.recall.trial"
	opDelete       operation = "memory.delete"
	opPromote      operation = "memory.promote"
	opReindex      operation = "memory.reindex"
	opAuditAppend  operation = "audit.append"
	opAuditList    operation = "audit.list"
	opFitness      operation = "fitness"
	opErase        operation = "erase"
	opExport       operation = "memory.export"
	opExportPerson operation = "memory.export.person"
	opEraseScope   operation = "erase.scope"
	opErasePerson  operation = "erase.scope.person"
)

// permissions is the whole policy: who may do what, and to whose records. A
// component absent from an operation's row may not do it. Crew confinement is
// the ownCrew rows: an agent's runtime reaches its own crew's facts and no
// other crew's, whatever its request names.
var permissions = map[operation]map[workload.Component]access{
	opCapabilities: {workload.AgentRuntime: anyTarget, workload.Gateway: anyTarget, workload.Operator: anyTarget},
	opConversation: {workload.Gateway: anyTarget},
	// A crew's agents write their own crew's memory. Moot memory is written by promotion, and by an
	// administrator through the operator, which also edits a crew's facts, and deletes one by id. A
	// person's memory is written by the runtime for that person alone.
	opWriteCrew:   {workload.AgentRuntime: ownCrew, workload.Operator: anyTarget},
	opWritePerson: {workload.AgentRuntime: anyTarget},
	opWriteMoot:   {workload.Operator: anyTarget},
	// A trial's memory is written and recalled only by the runtime of the crew that owns the trial: the
	// crew is part of the scope's name, and a request that names another is refused.
	opWriteTrial:   {workload.AgentRuntime: ownCrew},
	opRecallTrial:  {workload.AgentRuntime: ownCrew},
	opDelete:       {workload.Operator: anyTarget},
	opRecallCrew:   {workload.AgentRuntime: ownCrew},
	opRecallPerson: {workload.AgentRuntime: anyTarget},
	opRecallMoot:   {workload.AgentRuntime: anyTarget},
	// Promotion moves a crew's facts to the Moot, where every crew reads them, and cannot be
	// undone. It is the operator's, at a crew's retirement, until a promotion rule exists.
	opPromote:     {workload.Operator: anyTarget},
	opReindex:     {workload.Operator: anyTarget},
	opAuditAppend: {workload.Gateway: anyTarget, workload.Operator: anyTarget},
	opAuditList:   {workload.Operator: anyTarget},
	opFitness:     {workload.Operator: anyTarget},
	opErase:       {workload.Gateway: anyTarget, workload.Operator: anyTarget},
	// Export and scope erasure: the Moot's and a crew's by the Moot-wide components (an admin's
	// request through the gateway, the operator at a crew's retirement), a person's only by the
	// gateway, which has authenticated that person. An agent's runtime never exports or erases.
	opExport:       {workload.Gateway: anyTarget, workload.Operator: anyTarget},
	opExportPerson: {workload.Gateway: anyTarget},
	opEraseScope:   {workload.Gateway: anyTarget, workload.Operator: anyTarget},
	opErasePerson:  {workload.Gateway: anyTarget},
}

// allowed reports whether the workload may make the operation on the crew the
// request names ("" when the operation names none).
func allowed(w workload.Workload, op operation, crew string) bool {
	switch permissions[op][w.Component] {
	case anyTarget:
		return true
	case ownCrew:
		return crew != "" && crew == w.Crew
	}
	return false
}

// writeOp and recallOp pick the row of a memory request from its scope.
func writeOp(ref store.ScopeRef) operation {
	switch ref.Scope {
	case store.ScopeCrew:
		return opWriteCrew
	case store.ScopePerson:
		return opWritePerson
	case store.ScopeTrial:
		return opWriteTrial
	}
	return opWriteMoot
}

func recallOp(ref store.ScopeRef) operation {
	switch ref.Scope {
	case store.ScopeCrew:
		return opRecallCrew
	case store.ScopePerson:
		return opRecallPerson
	case store.ScopeTrial:
		return opRecallTrial
	}
	return opRecallMoot
}

// crewOf is the crew a scope names (the owner of a trial), empty for the others.
func crewOf(ref store.ScopeRef) string {
	switch ref.Scope {
	case store.ScopeCrew:
		return ref.Ref
	case store.ScopeTrial:
		return store.TrialCrew(ref.Ref)
	}
	return ""
}

// exportOp and eraseScopeOp pick the row of an export or a scope erasure from its scope.
func exportOp(ref store.ScopeRef) operation {
	if ref.Scope == store.ScopePerson {
		return opExportPerson
	}
	return opExport
}

func eraseScopeOp(ref store.ScopeRef) operation {
	if ref.Scope == store.ScopePerson {
		return opErasePerson
	}
	return opEraseScope
}
