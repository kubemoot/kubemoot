/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package mesh_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

const agentCoordinator = "coordinator"

func agentTestCoordinator() mesh.Identity {
	return mesh.Identity{Namespace: "team", Crew: "alpha", Agent: "scout", Role: agentCoordinator}
}

// agentRoleUsage is one role's entry of testdata/agent-nats-usage.json.
type agentRoleUsage struct {
	Publish   []string          `json:"publish"`
	Subscribe []string          `json:"subscribe"`
	KV        map[string]string `json:"kv"`
	Objects   map[string]string `json:"objects"`
	Streams   map[string]string `json:"streams"`
}

type agentUsage struct {
	Agent          agentRoleUsage `json:"agent"`
	Coordinator    agentRoleUsage `json:"coordinator"`
	KnownUngranted struct {
		KV map[string]string `json:"kv"`
	} `json:"knownUngranted"`
}

func loadAgentUsage(t *testing.T) agentUsage {
	t.Helper()
	raw, err := os.ReadFile("testdata/agent-nats-usage.json")
	if err != nil {
		t.Fatal(err)
	}
	var u agentUsage
	if err := json.Unmarshal(raw, &u); err != nil {
		t.Fatal(err)
	}
	return u
}

func consumerCallSubjects(stream string) []string {
	return []string{
		"$JS.API.CONSUMER.CREATE." + stream, "$JS.API.CONSUMER.CREATE." + stream + ".>",
		"$JS.API.CONSUMER.DELETE." + stream + ".>", "$JS.API.CONSUMER.INFO." + stream + ".>",
		"$JS.FC." + stream + ".>",
	}
}

// expand spells out, without the operator's own helpers, what one role's usage needs: every asset
// is the crew's own ("<base>_<crew>").
func (r agentRoleUsage) expand(ns, crew, agent string) (pub, sub []string) {
	fill := strings.NewReplacer("{ns}", ns, "{crew}", crew, "{agent}", agent,
		"{chatAgent}", strings.ReplaceAll(agent, "-", "_"))
	for _, s := range r.Publish {
		pub = append(pub, fill.Replace(s))
	}
	for _, s := range r.Subscribe {
		sub = append(sub, fill.Replace(s))
	}
	for base, op := range r.KV {
		b := base + "_" + crew
		pub = append(pub, "$JS.API.STREAM.INFO.KV_"+b, "$JS.API.DIRECT.GET.KV_"+b, "$JS.API.DIRECT.GET.KV_"+b+".>")
		if op == "write" {
			pub = append(pub, "$KV."+b+".>")
		}
	}
	for base := range r.Objects {
		b, o := base+"_"+crew, "OBJ_"+base+"_"+crew
		pub = append(pub, "$JS.API.STREAM.INFO."+o, "$JS.API.STREAM.MSG.GET."+o, "$JS.API.DIRECT.GET."+o,
			"$JS.API.DIRECT.GET."+o+".>", "$O."+b+".C.*", "$O."+b+".M.*", "$JS.API.STREAM.PURGE."+o)
		pub = append(pub, consumerCallSubjects(o)...)
	}
	for base := range r.Streams {
		s := base + "_" + crew
		pub = append(pub, "$JS.API.STREAM.INFO."+s, "$JS.ACK."+s+".>")
		pub = append(pub, consumerCallSubjects(s)...)
	}
	return pub, sub
}

func sortedUnique(in []string) []string {
	out := append([]string{}, in...)
	slices.Sort(out)
	return slices.Compact(out)
}

func diffGrants(t *testing.T, who, kind string, got, want []string) {
	t.Helper()
	got, want = sortedUnique(got), sortedUnique(want)
	for _, s := range want {
		if !slices.Contains(got, s) {
			t.Errorf("%s cannot %s %q, which the agent-runtime uses", who, kind, s)
		}
	}
	for _, s := range got {
		if !slices.Contains(want, s) {
			t.Errorf("%s holds %q to %s, which the agent-runtime does not use", who, s, kind)
		}
	}
}

// The agent user holds exactly what the agent-runtime uses, by role: a missing grant refuses the
// runtime (a coordinator that never hears a ready signal), an extra one widens the credential.
func TestAgentUserHoldsExactlyWhatTheRuntimeUses(t *testing.T) {
	u := loadAgentUsage(t)
	const ns, crew, agent = "team", "alpha", "scout-one"
	basePub, baseSub := u.Agent.expand(ns, crew, agent)
	coordPub, coordSub := u.Coordinator.expand(ns, crew, agent)
	cases := map[string]struct {
		role     string
		pub, sub []string
	}{
		"specialist":     {"specialist", basePub, baseSub},
		agentCoordinator: {agentCoordinator, append(slices.Clone(basePub), coordPub...), append(slices.Clone(baseSub), coordSub...)},
	}
	for name, c := range cases {
		id := mesh.Identity{Namespace: ns, Crew: crew, Agent: agent, Role: c.role}
		p := id.CrewPermissions(mesh.ComponentAgent)
		diffGrants(t, name, "publish", p.Publish, c.pub)
		diffGrants(t, name, "subscribe", p.Subscribe, c.sub)
	}
}

// Every grant names the crew's own namespace and crew: another namespace's or crew's subjects are
// never reachable.
func TestAgentUserGrantsStayInTheCrewsNamespace(t *testing.T) {
	id := agentTestCoordinator()
	p := id.CrewPermissions(mesh.ComponentAgent)
	for _, s := range append(slices.Clone(p.Publish), p.Subscribe...) {
		switch {
		case strings.HasPrefix(s, "kubemoot.") && strings.Contains(s, ".team."):
			if !strings.Contains(s, ".team.alpha.") && !strings.HasPrefix(s, "kubemoot.chat.team.") {
				t.Errorf("%q names the namespace but not the crew", s)
			}
		case strings.HasPrefix(s, "kubemoot.discuss.") || strings.HasPrefix(s, "kubemoot.lifecycle.") ||
			strings.HasPrefix(s, "kubemoot.coordinator.") || strings.HasPrefix(s, "kubemoot.artifacts."):
			t.Errorf("%q is a crew subject that names no namespace", s)
		}
	}
}

// The known ungranted assets stay ungranted until their design settles: the entry leaves the fixture
// in the same change that grants it.
func TestKnownUngrantedAssetsAreNotGranted(t *testing.T) {
	u := loadAgentUsage(t)
	id := agentTestCoordinator()
	p := id.CrewPermissions(mesh.ComponentAgent)
	for bucket := range u.KnownUngranted.KV {
		for _, s := range p.Publish {
			if strings.Contains(s, bucket) {
				t.Errorf("the agent user holds %q, but %s is a known ungranted bucket", s, bucket)
			}
		}
	}
	if len(u.KnownUngranted.KV) == 0 {
		t.Error("the fixture lists no known ungranted bucket; PerformanceHistory still uses one")
	}
}
