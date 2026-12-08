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
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

// placementUsage is testdata/placement-nats-usage.json: what the placement service uses on the bus.
type placementUsage struct {
	Publish   []string            `json:"publish"`
	Buckets   map[string][]string `json:"buckets"`
	Subscribe []string            `json:"subscribe"`
}

// subjectMatches reports whether a NATS permission pattern (with * and a trailing >) covers a subject.
func subjectMatches(pattern, subject string) bool {
	p, s := strings.Split(pattern, "."), strings.Split(subject, ".")
	for i, tok := range p {
		if tok == ">" {
			return len(s) > i
		}
		if i >= len(s) || (tok != "*" && tok != s[i]) {
			return false
		}
	}
	return len(p) == len(s)
}

func covered(grants []string, subject string) bool {
	for _, g := range grants {
		if subjectMatches(g, subject) {
			return true
		}
	}
	return false
}

// The subjects a bucket's watch and write need, spelled out here so the test does not borrow the
// operator's own helpers.
func bucketSubjects(bucket string, ops []string) []string {
	out := []string{}
	for _, op := range ops {
		switch op {
		case "watch":
			out = append(out, "$JS.API.STREAM.INFO.KV_"+bucket, "$JS.API.DIRECT.GET.KV_"+bucket+".key",
				"$JS.API.CONSUMER.CREATE.KV_"+bucket, "$JS.API.CONSUMER.CREATE.KV_"+bucket+".consumer.$KV."+bucket+".>",
				"$JS.API.CONSUMER.DELETE.KV_"+bucket+".consumer", "$JS.API.CONSUMER.INFO.KV_"+bucket+".consumer")
		case "write":
			out = append(out, "$KV."+bucket+".key")
		}
	}
	return out
}

func TestPlacementUserCoversEverySubjectTheServiceUses(t *testing.T) {
	raw, err := os.ReadFile("testdata/placement-nats-usage.json")
	if err != nil {
		t.Fatal(err)
	}
	var u placementUsage
	if err := json.Unmarshal(raw, &u); err != nil {
		t.Fatal(err)
	}
	p := mesh.ClusterPermissions(mesh.ClusterPlacement)
	need := append([]string{}, u.Publish...)
	for b, ops := range u.Buckets {
		need = append(need, bucketSubjects(b, ops)...)
	}
	for _, s := range need {
		if !covered(p.Publish, s) {
			t.Errorf("the placement user cannot publish %q, which the placement service uses", s)
		}
	}
	for _, s := range u.Subscribe {
		if !covered(p.Subscribe, s) {
			t.Errorf("the placement user cannot subscribe to %q", s)
		}
	}
}

func TestPlacementUserHoldsNothingBeyondItsFamilies(t *testing.T) {
	for _, g := range mesh.ClusterPermissions(mesh.ClusterPlacement).Publish {
		switch {
		case strings.HasPrefix(g, "$JS.API.STREAM.PURGE."):
			if g != "$JS.API.STREAM.PURGE.KV_kubemoot_server_tickets" {
				t.Errorf("placement may purge only the tickets bucket, holds %q", g)
			}
		case g == "kubemoot.server.model.*", strings.HasPrefix(g, "$KV."), strings.HasPrefix(g, "$JS."):
		default:
			t.Errorf("unexpected placement grant %s", fmt.Sprint(g))
		}
	}
}
