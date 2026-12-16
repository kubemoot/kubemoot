package api

import (
	"errors"
	"net/http"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/peerpolicy"
)

func formed(phase string) *fakeRecruitments {
	return &fakeRecruitments{records: map[string]*Recruitment{"r1": {
		Name: "r1", Crew: crewA, ThreadID: callerTid, Scope: "crew", Phase: phase, SubCrew: crewB}}}
}

// The parent asks its own sub-crew through the door, though no installer listed that pair.
func TestAParentAsksItsOwnReadySubcrewThroughTheDoor(t *testing.T) {
	p := peerpolicy.Default()
	m := newPeerSetupRecruiting(t, p, fakeCrews{standardCrews()}, formed("Ready"))
	m.openCallerThread(t)
	code, got := m.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusAccepted || got.Outcome != bus.PeerAskResponseOutcomeAccepted {
		t.Fatalf("the call: %d %+v", code, got)
	}
}

// Only the sub-crew of that thread, once Ready, and never a crew the installer did not list.
func TestOnlyTheRequestingThreadsReadySubcrewIsCallable(t *testing.T) {
	other := formed("Ready")
	other.records["r1"].ThreadID = "another-thread"
	foreign := formed("Ready")
	foreign.records["r1"].Crew = crewB
	seat := formed("Ready")
	seat.records["r1"].Scope = "agent"
	broken := formed("Ready")
	broken.err = errors.New("unreadable")
	for name, store := range map[string]RecruitmentStore{"still forming": formed("Forming"), "another thread": other,
		"another parent": foreign, "a seat, not a crew": seat, "an unreadable list": broken, "no recruitments": nil} {
		t.Run(name, func(t *testing.T) {
			m := newPeerSetupRecruiting(t, peerpolicy.Default(), fakeCrews{standardCrews()}, store)
			m.openCallerThread(t)
			if _, got := m.call(t, tokenCrewA, callBody(crewB, callerTid)); got.Outcome == bus.PeerAskResponseOutcomeAccepted {
				t.Errorf("the call was admitted")
			}
			if len(m.requestsOfB(t)) != 0 {
				t.Errorf("a refused call left a trace")
			}
		})
	}
}
