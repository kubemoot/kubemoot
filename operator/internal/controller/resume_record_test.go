package controller

import (
	"errors"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

type resumeKVStub struct {
	value []byte
	err   error
}

func (s resumeKVStub) GetKVValue(_, _ string) ([]byte, error) { return s.value, s.err }

// A spec whose hash matches is not enough to skip the publish: when the record
// is missing (or unreadable) the resumes are republished.
func TestResumeRecordPresent(t *testing.T) {
	scope := crewscope.Scope{Namespace: selCrew, Crew: "homelab-pilot"}
	cases := []struct {
		name string
		kv   resumeKVStub
		want bool
	}{
		{"record exists", resumeKVStub{value: []byte("[]")}, true},
		{"spec hash unchanged but record missing", resumeKVStub{}, false},
		{"store unreadable", resumeKVStub{err: errors.New("down")}, false},
	}
	for _, c := range cases {
		if got := resumeRecordPresent(c.kv, scope); got != c.want {
			t.Errorf("%s: present = %v, want %v", c.name, got, c.want)
		}
	}
}
