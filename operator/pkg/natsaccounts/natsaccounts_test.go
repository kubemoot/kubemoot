/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package natsaccounts_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/jwt/v2"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
)

func authority(t *testing.T) *natsaccounts.Authority {
	t.Helper()
	trust, err := natsaccounts.NewTrust()
	if err != nil {
		t.Fatal(err)
	}
	a, err := natsaccounts.NewAuthority(trust)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestTheSameTrustGivesTheSameBundle(t *testing.T) {
	trust, _ := natsaccounts.NewTrust()
	a, _ := natsaccounts.NewAuthority(trust)
	b, _ := natsaccounts.NewAuthority(trust)
	if a.Bundle().SystemAccountID != b.Bundle().SystemAccountID {
		t.Fatal("a restart of the operator must find the same system account")
	}
	oa, _ := jwt.DecodeOperatorClaims(a.Bundle().OperatorJWT)
	ob, _ := jwt.DecodeOperatorClaims(b.Bundle().OperatorJWT)
	if oa.Subject != ob.Subject || oa.SystemAccount != ob.SystemAccount {
		t.Fatal("the operator identity must survive a restart")
	}
}

func TestAnAuthorityNeedsBothSeeds(t *testing.T) {
	if _, err := natsaccounts.NewAuthority(natsaccounts.Trust{}); err == nil {
		t.Fatal("an empty trust must be refused")
	}
	trust, _ := natsaccounts.NewTrust()
	trust.OperatorSeed = []byte("not a seed")
	if _, err := natsaccounts.NewAuthority(trust); err == nil {
		t.Fatal("a damaged seed must be refused")
	}
}

func TestTheServerConfigTrustsTheOperatorAndKeepsAccountsOnDisk(t *testing.T) {
	trust, _ := natsaccounts.NewTrust()
	a, _ := natsaccounts.NewAuthority(trust)
	b := a.Bundle()
	cfg := b.Config("/data/resolver")
	for _, want := range []string{"operator: " + b.OperatorJWT, "system_account: " + b.SystemAccountID, "type: full",
		`dir: "/data/resolver"`, "allow_delete: true", "resolver_preload", b.SystemAccountJWT, "max_control_line"} {
		if !strings.Contains(cfg, want) {
			t.Errorf("the config lacks %q", want)
		}
	}
	if strings.Contains(cfg, string(trust.OperatorSeed)) || strings.Contains(cfg, string(trust.SystemAccountSeed)) {
		t.Error("the config must carry no seed")
	}
}

func TestAUserMustExpireAndNameBothLists(t *testing.T) {
	seed, _ := natsaccounts.NewAccountSeed()
	acc, err := authority(t).Account(seed, natsaccounts.AccountSpec{Name: nsTeam, DiskBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	full := mesh.Permissions{Publish: []string{"a"}, Subscribe: []string{"b"}}
	if _, err = acc.MintUser(natsaccounts.UserSpec{Name: "u", Permissions: full}); !errors.Is(err, natsaccounts.ErrNoExpiry) {
		t.Errorf("a credential with no lifetime: %v", err)
	}
	for name, p := range map[string]mesh.Permissions{
		"no subscribe": {Publish: []string{"a"}}, "no publish": {Subscribe: []string{"b"}}, "neither": {},
	} {
		_, err = acc.MintUser(natsaccounts.UserSpec{Name: "u", Permissions: p, TTL: time.Hour})
		if !errors.Is(err, natsaccounts.ErrEmptyAllowList) {
			t.Errorf("%s: %v", name, err)
		}
	}
	c, err := acc.MintUser(natsaccounts.UserSpec{Name: "u", Tags: []string{"crew:alpha"}, Permissions: full, TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	wantUserCertificate(t, c)
}

func wantUserCertificate(t *testing.T, c natsaccounts.Creds) {
	t.Helper()
	uc, err := jwt.DecodeUserClaims(c.JWT)
	if err != nil {
		t.Fatal(err)
	}
	if uc.Expires == 0 || uc.IssuerAccount != "" || len(uc.AllowedConnectionTypes) != 1 || uc.Name != "u" {
		t.Errorf("claims %+v", uc.User)
	}
	if !strings.Contains(string(c.File), "BEGIN NATS USER JWT") {
		t.Error("the creds file is not a creds file")
	}
	if _, err = c.Sign([]byte("nonce")); err != nil {
		t.Error(err)
	}
}

func TestAnAccountCarriesTheCapAndRequiresStreamSizes(t *testing.T) {
	seed, _ := natsaccounts.NewAccountSeed()
	acc, err := authority(t).Account(seed, natsaccounts.AccountSpec{Name: nsTeam, DiskBytes: 5 << 30})
	if err != nil {
		t.Fatal(err)
	}
	ac, _ := jwt.DecodeAccountClaims(acc.JWT)
	l := ac.Limits.JetStreamLimits
	if l.DiskStorage != 5<<30 || l.MemoryStorage != 0 || !l.MaxBytesRequired {
		t.Errorf("limits %+v", l)
	}
	none, _ := authority(t).Account(seed, natsaccounts.AccountSpec{Name: "sys"})
	nc, _ := jwt.DecodeAccountClaims(none.JWT)
	if nc.Limits.DiskStorage != 0 {
		t.Error("an account with no storage must have JetStream off")
	}
}

func TestANamespaceAccountOffersTheFeedBehindATokenAndTakesTheWakeService(t *testing.T) {
	spec := natsaccounts.NamespaceAccountSpec(nsTeam, 1<<30, "AKUBEMOOT", nil)
	if len(spec.Exports) != len(natsaccounts.FeedKinds) {
		t.Fatalf("exports %+v", spec.Exports)
	}
	for _, e := range spec.Exports {
		if !e.ApprovalRequired || e.Service {
			t.Errorf("a feed export is a stream that needs approval: %+v", e)
		}
	}
	if len(spec.Imports) != 1 || !spec.Imports[0].Service || spec.Imports[0].Subject != natsaccounts.WakeSubject {
		t.Errorf("imports %+v", spec.Imports)
	}
	if got := natsaccounts.FeedLocal("discuss", nsTeam); got != "from.team.kubemoot.discuss.team.>" {
		t.Errorf("feed local %q", got)
	}
}

func TestAProvisionedCrewHasEveryAssetTheProfilesName(t *testing.T) {
	id := mesh.Identity{Namespace: nsTeam, Crew: crewAlpha}
	if id.DiscussStream() != "KUBEMOOT_DISCUSS_alpha" || id.ConversationsBucket() != "kubemoot_conversations_alpha" ||
		id.StateBucket() != "kubemoot_agent_state_alpha" || id.WorkspaceBucket() != "kubemoot_workspace_alpha" {
		t.Error("names are <kind>_<crew>")
	}
}
