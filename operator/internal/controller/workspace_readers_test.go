package controller

import (
	"testing"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const testHead = "workspace_head"

func TestReadsStoredResults(t *testing.T) {
	declared := func(access kubemootv1alpha1.WorkspaceAccess, enabled, disabled []string) workspaceResolution {
		d := workspaceDecision{access: access, source: kubemootv1alpha1.WorkspaceAccessSourceAgent}
		return workspaceResolution{decision: d,
			tools: applyWorkspaceAccess(enabled, disabled, d, kubemootv1alpha1.WorkspaceQueryEngine(""))}
	}
	implicit := func(enabled, disabled []string) workspaceResolution {
		return workspaceResolution{tools: workspaceTools{enabled: enabled, disabled: disabled}}
	}
	sidecar := &kubemootv1alpha1.Agent{Spec: kubemootv1alpha1.AgentSpec{
		Harness: &kubemootv1alpha1.HarnessSpec{Mode: kubemootv1alpha1.HarnessModeSidecar}}}
	cases := []struct {
		name  string
		agent *kubemootv1alpha1.Agent
		res   workspaceResolution
		want  bool
	}{
		{"read access, every tool", nil, declared(kubemootv1alpha1.WorkspaceAccessRead, nil, nil), true},
		{"read access beside a tool list", nil, declared(kubemootv1alpha1.WorkspaceAccessRead, []string{"pods_list"}, nil), true},
		{"read access, every reader disabled", nil, declared(kubemootv1alpha1.WorkspaceAccessReadWrite, nil,
			[]string{"workspace_query", testHead, "workspace_tail", "workspace_grep"}), false},
		{"write access only", nil, declared(kubemootv1alpha1.WorkspaceAccessWrite, []string{testHead}, nil), false},
		{"no access", nil, declared(kubemootv1alpha1.WorkspaceAccessNone, nil, nil), false},
		{"implicit, a reader listed", nil, implicit([]string{"workspace-mcp/workspace_grep"}, nil), true},
		{"implicit, an old name listed", nil, implicit([]string{"artifact_head"}, nil), true},
		{"implicit, a listed reader denied", nil, implicit([]string{testHead}, []string{testHead}), false},
		{"implicit, catalog tools only", nil, implicit([]string{"workspace_list", "workspace_describe"}, nil), false},
		{"implicit, no list", nil, implicit(nil, nil), false},
		{"turns run by a sidecar harness", sidecar, declared(kubemootv1alpha1.WorkspaceAccessRead, nil, nil), false},
	}
	for _, c := range cases {
		agent := c.agent
		if agent == nil {
			agent = &kubemootv1alpha1.Agent{}
		}
		if got := readsStoredResults(agent, c.res); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestOnlyAReaderAddsToTheResumeHash(t *testing.T) {
	plain := []AgentResume{{Name: testAlpha}}
	reader := []AgentResume{{Name: testAlpha, ReadsWorkspace: true}}
	if HashResumes(plain) == HashResumes(reader) {
		t.Error("becoming a reader must change the hash")
	}
}
