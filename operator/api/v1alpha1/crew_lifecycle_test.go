package v1alpha1

import (
	"regexp"
	"testing"
)

func TestACrewWithNoLifecycleIsStanding(t *testing.T) {
	var nilCrew *Crew
	if nilCrew.IsEphemeral() {
		t.Fatal("no crew is not ephemeral")
	}
	c := &Crew{}
	if c.IsEphemeral() || c.LifecycleMode() != CrewLifecycleStanding {
		t.Fatal("a crew that declares no lifecycle is standing")
	}
	c.Spec.Lifecycle = &CrewLifecycle{}
	if c.IsEphemeral() || c.LifecycleMode() != CrewLifecycleStanding {
		t.Fatal("a lifecycle with no mode is standing")
	}
	c.Spec.Lifecycle.Mode = CrewLifecycleEphemeral
	if !c.IsEphemeral() || c.LifecycleMode() != CrewLifecycleEphemeral {
		t.Fatal("an ephemeral lifecycle is ephemeral")
	}
}

func TestAFormerIsHashedWithSHA256AndNeverKeptInClear(t *testing.T) {
	const principal = "alice@example.org"
	got := HashFormer(principal)
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(got) {
		t.Fatalf("not a SHA-256 in hexadecimal: %q", got)
	}
	if got != HashFormer(principal) || got == HashFormer("bob@example.org") {
		t.Fatal("the hash is stable and tells principals apart")
	}
	if HashFormer("") != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatal("the empty principal hashes to the SHA-256 of nothing")
	}
}
