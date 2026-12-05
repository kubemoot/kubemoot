package controller

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

// A crew whose only member is the coordinator publishes an empty JSON array under its scoped resume
// key, so the agent-runtime reads "alone" from a record instead of guessing from a missing one.
func TestAnEmptyCrewPublishesAnEmptyArrayUnderItsScopedKey(t *testing.T) {
	scope := crewscope.Scope{Namespace: selCrew, Crew: testCrewName}
	kv := newKV()

	if err := putEmptyCrewRecord(kv, scope); err != nil {
		t.Fatal(err)
	}

	got, _ := kv.GetKVValue(resumeBucket(scope.Crew), scope.ResumeKey())
	var parsed []json.RawMessage
	if err := json.Unmarshal(got, &parsed); err != nil || parsed == nil || len(parsed) != 0 {
		t.Errorf("record = %q, want a JSON array with no element (parse error %v)", got, err)
	}
	if !resumeRecordPresent(kv, scope) {
		t.Error("the empty record must count as present, so the unchanged check does not skip a later publish")
	}
}

func TestAFailedWriteOfTheEmptyRecordIsReported(t *testing.T) {
	kv := newKV()
	kv.failPut = errors.New("nats down")
	if err := putEmptyCrewRecord(kv, crewscope.Scope{Namespace: selCrew, Crew: "c"}); err == nil {
		t.Error("a failed write must be an error, not a silent success")
	}
}

// The empty crew drops the resume index of agents that are gone, so the next agent added rebuilds it
// instead of matching an old hash.
func TestAnEmptyCrewRetiresItsResumeIndexAndAnAddedAgentRebuildsIt(t *testing.T) {
	f := newCrewResumeFixture(t)
	ctx := context.Background()
	if err := f.cl.Create(ctx, f.crew); err != nil {
		t.Fatal(err)
	}
	f.sync()
	if !f.exists() {
		t.Fatal("a crew with an agent must have a resume index")
	}

	// the only other agent leaves: the crew is the coordinator alone
	if err := f.cl.Delete(ctx, mkResumeAgent(unstartableCrewNS, "nodes", unstartableCrew, testRoleTooler, nil)); err != nil {
		t.Fatal(err)
	}
	// the index is owned by the coordinator, as the operator creates it
	f.sync()
	if f.exists() {
		err := f.cl.Get(ctx, types.NamespacedName{Namespace: unstartableCrewNS, Name: f.key.Name}, &kubemootv1alpha1.RAGSource{})
		t.Fatalf("the resume index of an empty crew must be retired (%v)", err)
	}

	// an agent is added: the normal path returns and the index is rebuilt
	if err := f.cl.Create(ctx, mkResumeAgent(unstartableCrewNS, "nodes", unstartableCrew, testRoleTooler, nil)); err != nil {
		t.Fatal(err)
	}
	f.sync()
	if !f.exists() {
		t.Error("one added agent must restore the resume index")
	}
}

// A failed list of the crew's agents says nothing about the crew: it must never read as empty.
func TestAFailedListOfAgentsIsNotAnEmptyCrew(t *testing.T) {
	scheme := agentReconcileScheme(t)
	coord := resumeCoordinator()
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(coord).Build()
	r := &AgentReconciler{Client: &failingAgentList{Client: cl}}

	if _, err := r.compileCrewResumes(context.Background(), coord, unstartableCrew); err == nil {
		t.Error("a list failure must be an error")
	}
}

// failingAgentList fails every list of Agents.
type failingAgentList struct{ client.Client }

func (f *failingAgentList) List(_ context.Context, list client.ObjectList, _ ...client.ListOption) error {
	if _, ok := list.(*kubemootv1alpha1.AgentList); ok {
		return errors.New("api down")
	}
	return nil
}
