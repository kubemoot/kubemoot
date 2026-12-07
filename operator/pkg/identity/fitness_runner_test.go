package identity

import "testing"

func TestIsFitnessRunnerIsExactlyTheNamespacesRunnerAccount(t *testing.T) {
	kube := func(subject string) *Identity { return &Identity{Issuer: IssuerKubernetes, Subject: subject} }
	for name, c := range map[string]struct {
		id   *Identity
		want bool
	}{
		"the runner of the namespace":     {kube("system:serviceaccount:ns:fitness-runner"), true},
		"the runner of another namespace": {kube("system:serviceaccount:other:fitness-runner"), false},
		"another account":                 {kube("system:serviceaccount:ns:fitness-runner-2"), false},
		"a prefix of the account":         {kube("system:serviceaccount:ns:fitness"), false},
		"a user named like the account":   {kube("fitness-runner"), false},
		"a subscriber with that subject":  {&Identity{Issuer: testIssuer, Subject: "system:serviceaccount:ns:fitness-runner"}, false},
		"no identity":                     {nil, false},
	} {
		if got := c.id.IsFitnessRunner("ns"); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
