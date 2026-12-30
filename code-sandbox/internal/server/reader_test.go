package server

import (
	"fmt"
	"strings"
	"testing"
)

// computeDescription is the execute_code description of the compute mode as it was before reader
// mode existed. The compute mode must keep it byte for byte.
const computeDescription = "Run a short program and return its stdout, stderr, and exit code. " +
	"Python 3 with the standard library only, or bash with coreutils, " +
	"including date and the time zone database for time-zone conversion and date arithmetic. " +
	"A program can read a stored result of this discussion in full: name its key in inputs, " +
	"for example inputs: [\"k8s-config/001-resources_get\"], and the program opens the file " +
	"./inputs/k8s-config/001-resources_get. Count, filter and total over all of that file, " +
	"not over rows you copied from a slice; a result in a format the file has (CSV text inside YAML, JSON) " +
	"is parsed by the program itself. Only this discussion's results can be named; a key of another " +
	"discussion or one that does not exist is refused. " +
	"The call itself, this program included, is kept in the discussion too: its key is the result's key " +
	"followed by .call (the call= key on its [CALL ...] line), and naming it in inputs opens the program " +
	"a colleague ran. " +
	"It cannot fetch data: no network, no cluster API, no kubectl, and no credentials. " +
	"Nothing arrives on stdin."

func executeDescription(t *testing.T, s *Server) string {
	t.Helper()
	tools, err := connect(t, s).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == toolExecute {
			return tool.Description
		}
	}
	t.Fatal("no execute_code tool")
	return ""
}

func TestComputeModeDescriptionIsUnchanged(t *testing.T) {
	if got := executeDescription(t, newServer(t)); got != computeDescription {
		t.Fatalf("compute mode description changed:\n%s", got)
	}
	if executeCodeDescription != computeDescription {
		t.Fatal("executeCodeDescription is not byte-identical to the compute mode's original")
	}
}

func TestReaderModeDescriptionNamesTheCapability(t *testing.T) {
	s := newServer(t)
	s.Reader = true
	got := executeDescription(t, s)
	for _, want := range []string{"kubectl", "ht GET", "== adds a query parameter", "$PROMETHEUS_URL", "read-only", "Secrets", "jq", "grep", "sort", "wc", "head"} {
		if !strings.Contains(got, want) {
			t.Errorf("reader description lacks %q:\n%s", want, got)
		}
	}
	for _, not := range []string{"no kubectl", "no cluster API", "cannot fetch data", "temperature", "nvidia", "DCGM"} {
		if strings.Contains(got, not) {
			t.Errorf("reader description holds %q:\n%s", not, got)
		}
	}
	if got == computeDescription {
		t.Fatal("reader mode kept the compute description")
	}
}

// Both languages hold the same access in reader mode, so the description must offer both: a model
// told only of bash never writes the Python a count or a join is safer in.
func TestReaderDescriptionOffersBothLanguages(t *testing.T) {
	got := readerDescription(nil)
	if !strings.Contains(got, "bash or Python") {
		t.Errorf("reader description names one language only:\n%s", got)
	}
	if strings.Contains(got, "A bash program may read") {
		t.Errorf("reader description still limits reading to bash:\n%s", got)
	}
	if none := readerDescription([]string{"flux"}); strings.Contains(none, "bash or Python") {
		t.Errorf("no reader tool is there, yet the description offers reading:\n%s", none)
	}
}

func TestReaderDescriptionListsTheCommandsFound(t *testing.T) {
	s := newServer(t)
	s.Reader = true
	s.Commands = []string{"curl", "flux", "ht", "jq", "kubectl"}
	got := executeDescription(t, s)
	if want := "These commands are on PATH: curl, flux, ht, jq, kubectl. grep, sort"; !strings.Contains(got, want) {
		t.Errorf("description lacks %q:\n%s", want, got)
	}
}

func TestDefaultReaderDescriptionNamesTheImageTools(t *testing.T) {
	got := readerDescription([]string{"curl", "ht", "jq", "kubectl"})
	for _, want := range []string{"kubectl", "ht", "jq", "curl", "grep", "head", "Nothing arrives on stdin."} {
		if !strings.Contains(got, want) {
			t.Errorf("description lacks %q:\n%s", want, got)
		}
	}
}

func TestComputeDescriptionIgnoresCommands(t *testing.T) {
	s := newServer(t)
	s.Commands = []string{"flux"}
	if got := executeDescription(t, s); got != computeDescription {
		t.Fatalf("compute mode description changed:\n%s", got)
	}
}

func TestCommandListIsCapped(t *testing.T) {
	names := make([]string, maxListedCommands+3)
	for i := range names {
		names[i] = fmt.Sprintf("tool%02d", i)
	}
	if got := commandList(names[:maxListedCommands]); strings.Contains(got, "more") {
		t.Errorf("a full list is counted short: %s", got)
	}
	got := commandList(names)
	if !strings.HasSuffix(got, "tool39 and 3 more") || strings.Contains(got, "tool40") {
		t.Errorf("capped list = %s", got)
	}
}

func TestReaderDescriptionNamesOnlyTheReadersAProgramHas(t *testing.T) {
	const kubectl, ht = "the cluster with kubectl", "HTTP services with ht"
	for _, tc := range []struct {
		commands            []string
		wantKubectl, wantHt bool
	}{
		{nil, true, true},
		{[]string{"ht", "kubectl"}, true, true},
		{[]string{"flux", "kubectl"}, true, false},
		{[]string{"ht"}, false, true},
		{[]string{"flux"}, false, false},
	} {
		got := readerDescription(tc.commands)
		if strings.Contains(got, kubectl) != tc.wantKubectl || strings.Contains(got, ht) != tc.wantHt {
			t.Errorf("%v: %s", tc.commands, got)
		}
		if !strings.Contains(got, "Access is read-only") {
			t.Errorf("%v: the limits are gone: %s", tc.commands, got)
		}
	}
}
