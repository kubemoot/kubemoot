/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package dashboardmap

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const chartDir = "../../chart/kubemoot-operator"

type entry struct {
	Kind      string   `json:"kind"`
	Dashboard string   `json:"dashboard"`
	Panel     *int     `json:"panel"`
	Path      string   `json:"path"`
	Variables []string `json:"variables"`
}

type mapFile struct {
	Entries []entry `json:"entries"`
}

type dashboard struct {
	UID        string `json:"uid"`
	Templating struct {
		List []struct {
			Name string `json:"name"`
		} `json:"list"`
	} `json:"templating"`
	Panels []panel `json:"panels"`
}

type panel struct {
	ID     int     `json:"id"`
	Panels []panel `json:"panels"`
}

func readFile(t *testing.T, rel string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(chartDir, rel))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func schema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(readFile(t, "dashboard-map/map.schema.json")))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("map.schema.json", doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile("map.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func validate(t *testing.T, s *jsonschema.Schema, data []byte) error {
	t.Helper()
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return s.Validate(inst)
}

// shipped reads every dashboard of the chart, by uid.
func shipped(t *testing.T) map[string]dashboard {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(chartDir, "dashboards", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no shipped dashboards: %v", err)
	}
	out := map[string]dashboard{}
	for _, f := range files {
		var d dashboard
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &d); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		want := strings.TrimSuffix(filepath.Base(f), ".json")
		if d.UID != want {
			t.Errorf("%s: uid %q, want %q (the uid is the file name, so it never changes)", f, d.UID, want)
		}
		out[d.UID] = d
	}
	return out
}

func panelIDs(ps []panel, seen map[int]int) {
	for _, p := range ps {
		seen[p.ID]++
		panelIDs(p.Panels, seen)
	}
}

func TestMapValidatesAgainstItsSchema(t *testing.T) {
	if err := validate(t, schema(t), readFile(t, "dashboard-map/map.json")); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaRejectsABrokenMap(t *testing.T) {
	s := schema(t)
	good := `{"kind":"Pod","dashboard":"kubemoot-overview","path":"/d/x/y?var-pod={pod}","variables":["pod"]}`
	wrap := func(e string) []byte {
		return []byte(`{"version":1,"adapter":"grafana","entries":[` + e + `]}`)
	}
	if err := validate(t, s, wrap(good)); err != nil {
		t.Fatalf("the control entry must pass: %v", err)
	}
	cases := map[string][]byte{
		"unknown kind":      wrap(strings.Replace(good, "Pod", "Deployment", 1)),
		"base address":      wrap(strings.Replace(good, `"/d/x/y`, `"http://grafana.example/d/x/y`, 1)),
		"no path":           wrap(`{"kind":"Pod","dashboard":"a","variables":[]}`),
		"unknown variable":  wrap(strings.Replace(good, `["pod"]`, `["node"]`, 1)),
		"panel not integer": wrap(strings.Replace(good, `"path"`, `"panel":"8","path"`, 1)),
		"extra field":       wrap(strings.Replace(good, `"path"`, `"url":"x","path"`, 1)),
		"no entries":        []byte(`{"version":1,"adapter":"grafana","entries":[]}`),
		"other version":     []byte(`{"version":2,"adapter":"grafana","entries":[` + good + `]}`),
		"other adapter":     []byte(`{"version":1,"adapter":"nagios","entries":[` + good + `]}`),
	}
	for name, doc := range cases {
		if err := validate(t, s, doc); err == nil {
			t.Errorf("%s: the schema accepted it", name)
		}
	}
}

func TestEveryEntryNamesAShippedDashboardAndPanel(t *testing.T) {
	var m mapFile
	if err := json.Unmarshal(readFile(t, "dashboard-map/map.json"), &m); err != nil {
		t.Fatal(err)
	}
	dashboards := shipped(t)
	placeholder := regexp.MustCompile(`\{([a-z]+)\}`)
	for _, e := range m.Entries {
		d, ok := dashboards[e.Dashboard]
		if !ok {
			t.Errorf("%s -> %s: no shipped dashboard has that uid", e.Kind, e.Dashboard)
			continue
		}
		if !strings.HasPrefix(e.Path, "/d/"+e.Dashboard+"/") {
			t.Errorf("%s -> %s: the path %q does not open that dashboard", e.Kind, e.Dashboard, e.Path)
		}
		if e.Panel != nil {
			ids := map[int]int{}
			panelIDs(d.Panels, ids)
			if ids[*e.Panel] == 0 {
				t.Errorf("%s -> %s: dashboard has no panel %d", e.Kind, e.Dashboard, *e.Panel)
			}
			if !strings.Contains(e.Path, "viewPanel="+itoa(*e.Panel)) {
				t.Errorf("%s -> %s: the path %q does not open panel %d", e.Kind, e.Dashboard, e.Path, *e.Panel)
			}
		}
		checkVariables(t, e, d, placeholder)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// checkVariables holds the path's placeholders equal to the declared variables, and each one a template variable of the dashboard.
func checkVariables(t *testing.T, e entry, d dashboard, placeholder *regexp.Regexp) {
	t.Helper()
	have := map[string]bool{}
	for _, v := range d.Templating.List {
		have[v.Name] = true
	}
	used := map[string]bool{}
	for _, m := range placeholder.FindAllStringSubmatch(e.Path, -1) {
		used[m[1]] = true
	}
	declared := append([]string(nil), e.Variables...)
	sort.Strings(declared)
	got := make([]string, 0, len(used))
	for v := range used {
		got = append(got, v)
	}
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(declared, ",") {
		t.Errorf("%s -> %s: the path uses %v but variables lists %v", e.Kind, e.Dashboard, got, declared)
	}
	for _, v := range e.Variables {
		if !have[v] {
			t.Errorf("%s -> %s: the dashboard has no template variable %q", e.Kind, e.Dashboard, v)
		}
		if !strings.Contains(e.Path, "var-"+v+"={"+v+"}") {
			t.Errorf("%s -> %s: the path does not pass var-%s", e.Kind, e.Dashboard, v)
		}
	}
}

func TestShippedDashboardsHaveStablePanelIDs(t *testing.T) {
	for uid, d := range shipped(t) {
		ids := map[int]int{}
		panelIDs(d.Panels, ids)
		for id, n := range ids {
			if id <= 0 || n > 1 {
				t.Errorf("%s: panel id %d appears %d times, ids must be unique and positive", uid, id, n)
			}
		}
	}
}
