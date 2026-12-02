package crewscope

import (
	"errors"
	"os"
	"testing"
)

// The namespace and crew most tests scope to.
const (
	testNamespace = "team-a"
	testCrew      = "pilot"
)

func mustScope(t *testing.T, ns, crew string) Scope {
	t.Helper()
	s, err := New(ns, crew)
	if err != nil {
		t.Fatalf("New(%q, %q): %v", ns, crew, err)
	}
	return s
}

func TestSubjectsCarryNamespaceBeforeCrew(t *testing.T) {
	s := mustScope(t, testNamespace, testCrew)
	cases := map[string]string{
		"request": s.RequestSubject(),
		"discuss": s.DiscussSubject("broadcast", "t-1"),
		"filter":  s.DiscussFilter(),
		"log":     s.CoordinatorSubject("t-1"),
	}
	want := map[string]string{
		"request": "kubemoot.request.team-a.pilot.q",
		"discuss": "kubemoot.discuss.team-a.pilot.broadcast.t-1",
		"filter":  "kubemoot.discuss.team-a.pilot.>",
		"log":     "kubemoot.coordinator.team-a.pilot.t-1",
	}
	for k, got := range cases {
		if got != want[k] {
			t.Errorf("%s = %q, want %q", k, got, want[k])
		}
	}
}

func TestSameCrewNameInTwoNamespacesDiffers(t *testing.T) {
	a := mustScope(t, testNamespace, testCrew)
	b := mustScope(t, "team-b", testCrew)
	if a.RequestSubject() == b.RequestSubject() {
		t.Errorf("request subjects collide: %q", a.RequestSubject())
	}
	if a.DiscussFilter() == b.DiscussFilter() {
		t.Errorf("discuss filters collide: %q", a.DiscussFilter())
	}
	if a.DiscussSubject("general", "t") == b.DiscussSubject("general", "t") {
		t.Errorf("discuss subjects collide")
	}
}

func TestNewRejectsInvalidTokens(t *testing.T) {
	for _, c := range []struct{ ns, crew string }{
		{"", testCrew},
		{testNamespace, ""},
		{"team.a", testCrew},
		{testNamespace, "pi.lot"},
		{testNamespace, "pilot>"},
		{testNamespace, "*"},
		{"team a", testCrew},
	} {
		if _, err := New(c.ns, c.crew); err == nil {
			t.Errorf("New(%q, %q) accepted an invalid token", c.ns, c.crew)
		}
	}
}

func noFile(string) ([]byte, error) { return nil, os.ErrNotExist }

func TestResolveNamespacePrefersEnv(t *testing.T) {
	env := func(k string) string {
		if k == NamespaceEnv {
			return " team-a "
		}
		return ""
	}
	file := func(string) ([]byte, error) { return []byte("from-file"), nil }
	ns, err := ResolveNamespace(env, file)
	if err != nil || ns != testNamespace {
		t.Fatalf("got %q, %v; want team-a", ns, err)
	}
}

func TestResolveNamespaceFallsBackToServiceAccountFile(t *testing.T) {
	var readPath string
	file := func(p string) ([]byte, error) {
		readPath = p
		return []byte("team-b\n"), nil
	}
	ns, err := ResolveNamespace(func(string) string { return "" }, file)
	if err != nil || ns != "team-b" {
		t.Fatalf("got %q, %v; want team-b", ns, err)
	}
	if readPath != ServiceAccountNamespaceFile {
		t.Errorf("read %q, want %q", readPath, ServiceAccountNamespaceFile)
	}
}

func TestResolveNamespaceFailsWhenBothMissing(t *testing.T) {
	if _, err := ResolveNamespace(func(string) string { return "" }, noFile); !errors.Is(err, ErrNoNamespace) {
		t.Fatalf("want ErrNoNamespace, got %v", err)
	}
	empty := func(string) ([]byte, error) { return []byte("  \n"), nil }
	if _, err := ResolveNamespace(func(string) string { return "" }, empty); !errors.Is(err, ErrNoNamespace) {
		t.Fatalf("empty file: want ErrNoNamespace, got %v", err)
	}
}

func TestResolveNamespaceRejectsDottedValue(t *testing.T) {
	env := func(string) string { return "a.b" }
	if _, err := ResolveNamespace(env, noFile); err == nil {
		t.Fatal("a dotted namespace must be rejected")
	}
}

// Every asset of a crew is its own: the crew's name ends it, so a permission naming it reaches no
// other crew's.
func TestAssetsAreTheCrewsOwn(t *testing.T) {
	s := mustScope(t, testNamespace, testCrew)
	cases := map[string]string{
		s.DiscussStream():       "KUBEMOOT_DISCUSS_pilot",
		s.CoordinatorStream():   "KUBEMOOT_COORDINATOR_pilot",
		s.RequestStream():       "KUBEMOOT_REQUEST_pilot",
		s.ConversationsBucket(): "kubemoot_conversations_pilot",
		s.ScheduledBucket():     "kubemoot_scheduled_pilot",
		s.StateBucket():         "kubemoot_agent_state_pilot",
		s.MemoryBucket():        "kubemoot_crew_memory_pilot",
		s.WorkspaceBucket():     "kubemoot_workspace_pilot",
		s.FitnessBucket():       "kubemoot_fitness_artifacts_pilot",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	other := mustScope(t, testNamespace, "other")
	if s.DiscussStream() == other.DiscussStream() || s.MemoryBucket() == other.MemoryBucket() {
		t.Error("two crews must not share an asset")
	}
	// Another namespace's crew of the same name has the same assets: the namespace is the account.
	if s.WorkspaceBucket() != mustScope(t, "team-b", testCrew).WorkspaceBucket() {
		t.Error("the same crew name in another namespace is the same name inside its own account")
	}
}
