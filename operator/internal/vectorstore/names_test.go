/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package vectorstore

import (
	"strings"
	"testing"
)

func TestSchemaName(t *testing.T) {
	cases := map[string]string{
		"default":       "kubemoot_default",
		"homelab-pilot": "kubemoot_homelab_pilot",
		"a.b":           "kubemoot_a_b",
	}
	for ns, want := range cases {
		if got := SchemaName(ns); got != want {
			t.Errorf("SchemaName(%q) = %q, want %q", ns, got, want)
		}
	}
}

func TestSchemaNameKeepsTwoLongNamespacesApart(t *testing.T) {
	a := SchemaName(strings.Repeat("a", 60) + "-one")
	b := SchemaName(strings.Repeat("a", 60) + "-two")
	if len(a) > 63 || len(b) > 63 {
		t.Fatalf("names exceed the PostgreSQL limit: %d, %d", len(a), len(b))
	}
	if a == b {
		t.Fatalf("two different namespaces share the schema %q", a)
	}
	if a != SchemaName(strings.Repeat("a", 60)+"-one") {
		t.Fatal("the schema name is not stable")
	}
}

func TestCollectionNameLeavesRoomForTheTableAndARebuild(t *testing.T) {
	if got := CollectionName("k8s-docs"); got != "k8s_docs" {
		t.Errorf("got %q", got)
	}
	long := CollectionName(strings.Repeat("x", 63))
	if room := 63 - len(Table(long)) - rebuildSuffixLength; room < 0 {
		t.Errorf("collection %q is %d too long for a rebuild's suffix", long, -room)
	}
	if CollectionName(strings.Repeat("x", 63)) == CollectionName(strings.Repeat("x", 62)) {
		t.Error("two different long names share a collection")
	}
}

func TestParseEndpoint(t *testing.T) {
	cases := []struct {
		in   string
		want Endpoint
	}{
		{"pg", Endpoint{"pg", 5432, DefaultDatabase}},
		{"pg:6543", Endpoint{"pg", 6543, DefaultDatabase}},
		{"pg.db.svc:5432/kubemoot", Endpoint{"pg.db.svc", 5432, "kubemoot"}},
		{"pg/kubemoot", Endpoint{"pg", 5432, "kubemoot"}},
	}
	for _, c := range cases {
		got, err := ParseEndpoint(c.in)
		if err != nil || got != c.want {
			t.Errorf("ParseEndpoint(%q) = %+v, %v; want %+v", c.in, got, err, c.want)
		}
		if again, err := ParseEndpoint(got.String()); err != nil || again != got {
			t.Errorf("String() of %+v does not read back: %+v, %v", got, again, err)
		}
	}
}

func TestParseEndpointRefusesWhatItCannotUse(t *testing.T) {
	for _, in := range []string{"", ":5432", "postgres://u:p@pg/db", "user:pw@pg:5432", "pg:abc", "pg:0", "pg:70000", "pg:05432"} {
		if got, err := ParseEndpoint(in); err == nil {
			t.Errorf("ParseEndpoint(%q) = %+v, want an error", in, got)
		}
	}
}
