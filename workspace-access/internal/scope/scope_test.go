package scope

import (
	"errors"
	"os"
	"testing"
)

const (
	teamA     = "team-a"
	alphaCrew = "alpha"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func noFile(string) ([]byte, error) { return nil, os.ErrNotExist }

func TestReferenceFilterIsNamespacedAndPerCrew(t *testing.T) {
	if got := ReferenceFilter(teamA, alphaCrew); got != "kubemoot.artifacts.team-a.alpha.>" {
		t.Errorf("filter = %q", got)
	}
	if ReferenceFilter(teamA, alphaCrew) == ReferenceFilter("team-b", alphaCrew) {
		t.Error("two namespaces must not share a filter")
	}
	if ReferenceFilter(teamA, alphaCrew) == ReferenceFilter(teamA, "bravo") {
		t.Error("two crews must not share a filter")
	}
}

func TestResolveCrew(t *testing.T) {
	cases := map[string]struct {
		env  map[string]string
		want string
		bad  bool
	}{
		"env":             {env: map[string]string{CrewEnv: alphaCrew}, want: alphaCrew},
		"inbox prefix":    {env: map[string]string{InboxPrefixEnv: "_INBOX.alpha._workspace-read"}, want: alphaCrew},
		"env wins":        {env: map[string]string{CrewEnv: "bravo", InboxPrefixEnv: "_INBOX.alpha._workspace-read"}, want: "bravo"},
		"nothing":         {env: nil, bad: true},
		"short prefix":    {env: map[string]string{InboxPrefixEnv: "_INBOX.alpha"}, bad: true},
		"foreign prefix":  {env: map[string]string{InboxPrefixEnv: "other.alpha.x"}, bad: true},
		"wildcard crew":   {env: map[string]string{CrewEnv: "*"}, bad: true},
		"dotted crew":     {env: map[string]string{CrewEnv: "a.b"}, bad: true},
		"underscore crew": {env: map[string]string{CrewEnv: "a_b"}, bad: true},
	}
	for name, c := range cases {
		got, err := ResolveCrew(envOf(c.env))
		if c.bad != (err != nil) || got != c.want {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
}

func TestMaterializerSubjectFromNamespaceEnv(t *testing.T) {
	got, err := MaterializerSubject(envOf(map[string]string{NamespaceEnv: teamA, CrewEnv: alphaCrew}), noFile)
	if err != nil || got != "kubemoot.artifacts.team-a.alpha.>" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestMaterializerSubjectFallsBackToServiceAccountFile(t *testing.T) {
	file := func(p string) ([]byte, error) {
		if p != ServiceAccountNamespaceFile {
			t.Errorf("read %q", p)
		}
		return []byte("team-b\n"), nil
	}
	got, err := MaterializerSubject(envOf(map[string]string{CrewEnv: alphaCrew}), file)
	if err != nil || got != "kubemoot.artifacts.team-b.alpha.>" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestMaterializerSubjectOverride(t *testing.T) {
	got, err := MaterializerSubject(envOf(map[string]string{SubjectEnv: "custom.>"}), noFile)
	if err != nil || got != "custom.>" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestMaterializerSubjectFailsWithoutACrew(t *testing.T) {
	if _, err := MaterializerSubject(envOf(map[string]string{NamespaceEnv: teamA}), noFile); !errors.Is(err, ErrNoCrew) {
		t.Fatalf("want ErrNoCrew, got %v", err)
	}
}

func TestMaterializerSubjectFailsWithoutNamespace(t *testing.T) {
	if _, err := MaterializerSubject(envOf(map[string]string{CrewEnv: alphaCrew}), noFile); !errors.Is(err, ErrNoNamespace) {
		t.Fatalf("want ErrNoNamespace, got %v", err)
	}
	blank := func(string) ([]byte, error) { return []byte(" \n"), nil }
	if _, err := MaterializerSubject(envOf(map[string]string{CrewEnv: alphaCrew}), blank); !errors.Is(err, ErrNoNamespace) {
		t.Fatalf("blank file: want ErrNoNamespace, got %v", err)
	}
	if _, err := MaterializerSubject(envOf(map[string]string{NamespaceEnv: "a.b"}), noFile); err == nil {
		t.Fatal("a dotted namespace must be rejected")
	}
}
