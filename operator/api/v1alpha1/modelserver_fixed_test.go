/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package v1alpha1

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const ollamaModel = "qwen3:8b-fixed"

func fixedServer(pinned string, models ...string) *ModelServer {
	off := false
	s := &ModelServer{Spec: ModelServerSpec{Type: ServerTypeVLLM, Swappable: &off, PinnedModel: pinned}}
	for _, m := range models {
		s.Spec.Servers = append(s.Spec.Servers, VLLMServer{Model: m, Endpoint: "http://" + m + ":8000"})
	}
	return s
}

func TestSwappableIsTheDefault(t *testing.T) {
	var spec ModelServerSpec
	if !spec.IsSwappable() {
		t.Error("an unset spec.swappable means swappable")
	}
	on, off := true, false
	spec.Swappable = &on
	if !spec.IsSwappable() {
		t.Error("swappable: true is swappable")
	}
	spec.Swappable = &off
	if spec.IsSwappable() {
		t.Error("swappable: false is not swappable")
	}
}

func TestFixedModelOfASwappableServerIsNone(t *testing.T) {
	s := &ModelServer{Spec: ModelServerSpec{Type: ServerTypeVLLM, Servers: []VLLMServer{{Model: "a"}, {Model: "b"}}}}
	if got, err := s.FixedModel(); got != "" || err != nil {
		t.Errorf("FixedModel = %q, %v", got, err)
	}
	if !s.OffersModel("a") || !s.OffersModel("b") {
		t.Error("a swappable server offers every model")
	}
}

func TestFixedModelIsThePinnedOneOrTheOnlyOne(t *testing.T) {
	cases := map[string]struct {
		server *ModelServer
		want   string
	}{
		"pinned of several": {fixedServer("b", "a", "b"), "b"},
		"the only model":    {fixedServer("", "a"), "a"},
		"pinned and only":   {fixedServer("a", "a"), "a"},
	}
	for name, c := range cases {
		got, err := c.server.FixedModel()
		if err != nil || got != c.want {
			t.Errorf("%s: FixedModel = %q, %v; want %q", name, got, err, c.want)
		}
	}
}

func TestFixedModelRefusesWhatCannotBeSettled(t *testing.T) {
	cases := map[string]struct {
		server *ModelServer
		want   string
	}{
		"several and none pinned": {fixedServer("", "a", "b"), PinnedModelRequiredMessage},
		"unknown pinned":          {fixedServer("c", "a", "b"), PinnedModelUnknownMessage},
		"models not reported":     {fixedServer(""), PinnedModelPendingMessage},
	}
	for name, c := range cases {
		got, err := c.server.FixedModel()
		if err == nil || !strings.Contains(err.Error(), c.want) || got != "" {
			t.Errorf("%s: FixedModel = %q, %v; want an error with %q", name, got, err, c.want)
		}
		if c.server.OffersModel("a") {
			t.Errorf("%s: an unsettled fixed model offers nothing", name)
		}
	}
}

func TestFixedServerOffersOnlyItsFixedModel(t *testing.T) {
	s := fixedServer("b", "a", "b", "c")
	if !s.OffersModel("b") {
		t.Error("the fixed model is offered")
	}
	if s.OffersModel("a") || s.OffersModel("c") {
		t.Error("the other models of a fixed server are not offered")
	}
}

func TestPinnedModelOnAServerWithoutDiscoveredModelsIsTrusted(t *testing.T) {
	off := false
	s := &ModelServer{Spec: ModelServerSpec{Type: ServerTypeOllama, Swappable: &off, PinnedModel: ollamaModel}}
	if got, err := s.FixedModel(); got != ollamaModel || err != nil {
		t.Errorf("FixedModel = %q, %v", got, err)
	}
}

func TestOllamaServedModelsAreTheCatalogsPresentOnes(t *testing.T) {
	off := false
	s := &ModelServer{Spec: ModelServerSpec{Type: ServerTypeOllama, Swappable: &off}}
	s.Status.Models = []CatalogModel{{Name: "a", Present: true}, {Name: "b", Present: false}}
	if got, err := s.FixedModel(); got != "a" || err != nil {
		t.Errorf("FixedModel = %q, %v; want the only present model", got, err)
	}
	s.Status.Models = append(s.Status.Models, CatalogModel{Name: "c", Present: true})
	if _, err := s.FixedModel(); err == nil || !strings.Contains(err.Error(), PinnedModelRequiredMessage) {
		t.Errorf("two present models need a pin, got %v", err)
	}
}

// modelNamePairs is the file the placement code's tests read too: both sides must agree on
// which names are the same model.
func modelNamePairs(t *testing.T) []struct {
	A    string `json:"a"`
	B    string `json:"b"`
	Same bool   `json:"same"`
} {
	t.Helper()
	raw, err := os.ReadFile("../../../testdata/model-names.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Pairs []struct {
			A    string `json:"a"`
			B    string `json:"b"`
			Same bool   `json:"same"`
		} `json:"pairs"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Pairs) == 0 {
		t.Fatalf("model-names.json: %v (%d pairs)", err, len(doc.Pairs))
	}
	return doc.Pairs
}

func TestSameModelAgreesWithTheSharedNamePairs(t *testing.T) {
	for _, p := range modelNamePairs(t) {
		if got := SameModel(p.A, p.B); got != p.Same {
			t.Errorf("SameModel(%q, %q) = %v, want %v", p.A, p.B, got, p.Same)
		}
	}
}

func TestAFixedServerOffersItsModelByEitherSpellingOfTheTag(t *testing.T) {
	s := fixedServer("qwen3", "qwen3:latest", "other:8b")
	if got, err := s.FixedModel(); err != nil || got != "qwen3:latest" {
		t.Errorf("FixedModel = %q, %v; want the name the server serves", got, err)
	}
	if !s.OffersModel("qwen3") || !s.OffersModel("qwen3:latest") || s.OffersModel("other:8b") {
		t.Error("offers qwen3 and qwen3:latest but not another model")
	}
	if _, err := fixedServer("qwen3:14b", "qwen3:latest", "other:8b").FixedModel(); err == nil {
		t.Error("qwen3:14b is not qwen3:latest")
	}
}
