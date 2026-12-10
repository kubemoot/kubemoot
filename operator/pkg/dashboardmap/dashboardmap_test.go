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

func loadMap(t *testing.T) mapFile {
	t.Helper()
	var m mapFile
	if err := json.Unmarshal(readFile(t, "dashboard-map/map.json"), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestEveryEntryNamesAShippedDashboardAndPanel(t *testing.T) {
	for _, p := range checkMap(loadMap(t), shipped(t)) {
		t.Error(p)
	}
}

// checkMap returns one problem for each way the map disagrees with the dashboards.
func checkMap(m mapFile, dashboards map[string]dashboard) []string {
	var problems []string
	placeholder := regexp.MustCompile(`\{([a-z]+)\}`)
	for _, e := range m.Entries {
		d, ok := dashboards[e.Dashboard]
		if !ok {
			problems = append(problems, e.Kind+" -> "+e.Dashboard+": no shipped dashboard has that uid")
			continue
		}
		if !strings.HasPrefix(e.Path, "/d/"+e.Dashboard+"/") {
			problems = append(problems, e.Kind+" -> "+e.Dashboard+": the path "+e.Path+" does not open that dashboard")
		}
		if e.Panel != nil {
			ids := map[int]int{}
			panelIDs(d.Panels, ids)
			if ids[*e.Panel] == 0 {
				problems = append(problems, e.Kind+" -> "+e.Dashboard+": dashboard has no panel "+itoa(*e.Panel))
			}
			if !strings.Contains(e.Path, "viewPanel="+itoa(*e.Panel)) {
				problems = append(problems, e.Kind+" -> "+e.Dashboard+": the path does not open panel "+itoa(*e.Panel))
			}
		}
		problems = append(problems, variableProblems(e, d, placeholder)...)
	}
	return problems
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// variableProblems holds the path's placeholders equal to the declared variables, and each one a template variable of the dashboard.
func variableProblems(e entry, d dashboard, placeholder *regexp.Regexp) []string {
	var problems []string
	have := map[string]bool{}
	for _, v := range d.Templating.List {
		have[v.Name] = true
	}
	used := map[string]bool{}
	for _, m := range placeholder.FindAllStringSubmatch(e.Path, -1) {
		used[m[1]] = true
	}
	declared := map[string]bool{}
	for _, v := range e.Variables {
		declared[v] = true
		if !have[v] {
			problems = append(problems, e.Kind+" -> "+e.Dashboard+": the dashboard has no template variable "+v)
		}
		if !used[v] {
			problems = append(problems, e.Kind+" -> "+e.Dashboard+": variables lists "+v+" but the path has no {"+v+"}")
		}
	}
	for v := range used {
		if !declared[v] {
			problems = append(problems, e.Kind+" -> "+e.Dashboard+": the path has {"+v+"} but variables does not list it")
		}
	}
	return problems
}

func TestCheckMapRejectsADisagreement(t *testing.T) {
	dashboards := shipped(t)
	pod := entry{Kind: "Pod", Dashboard: "kubemoot-overview", Path: "/d/kubemoot-overview/kubemoot-overview?var-pod={pod}", Variables: []string{"pod"}}
	one := func(e entry) []string { return checkMap(mapFile{Entries: []entry{e}}, dashboards) }
	if p := one(pod); len(p) != 0 {
		t.Fatalf("the control entry must pass: %v", p)
	}
	panel := 9999
	cases := map[string]entry{}
	unknownUID := pod
	unknownUID.Dashboard, unknownUID.Path = "kubemoot-nothing", "/d/kubemoot-nothing/x?var-pod={pod}"
	cases["unknown uid"] = unknownUID
	unknownPanel := pod
	unknownPanel.Panel, unknownPanel.Path = &panel, pod.Path+"&viewPanel=9999"
	cases["unknown panel"] = unknownPanel
	unlisted := pod
	unlisted.Path += "&var-crew={crew}"
	cases["placeholder not in variables"] = unlisted
	unused := pod
	unused.Variables = []string{"pod", "crew"}
	cases["variable not in the path"] = unused
	noVar := pod
	noVar.Dashboard, noVar.Path = "kubemoot-retrieval", "/d/kubemoot-retrieval/x?var-pod={pod}"
	cases["dashboard lacks the variable"] = noVar
	for name, e := range cases {
		if len(one(e)) == 0 {
			t.Errorf("%s: checkMap accepted it", name)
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

// queryProblems reports a Grafana query that is not well formed: a backslash (a mis-escaped quote), an odd number of
// quotes, or unbalanced braces or parentheses. No PromQL parser is in the module, so this is the structure a stray
// escape breaks.
func queryProblems(q string) []string {
	var out []string
	if strings.Contains(q, `\`) {
		out = append(out, "holds a backslash")
	}
	if strings.Count(q, `"`)%2 != 0 {
		out = append(out, "has an odd number of quotes")
	}
	for _, br := range []struct{ open, closing string }{{"{", "}"}, {"(", ")"}} {
		if strings.Count(q, br.open) != strings.Count(q, br.closing) {
			out = append(out, "has unbalanced "+br.open+br.closing)
		}
	}
	return out
}

func TestQueryProblemsFindsABrokenQuery(t *testing.T) {
	good := `label_values(m{namespace=~"$namespace", agent=~"$agent"}, pod)`
	if p := queryProblems(good); len(p) != 0 {
		t.Fatalf("the control must pass: %v", p)
	}
	for name, q := range map[string]string{
		"stray escape":  `label_values(m{agent=~\\"$agent\\"}, pod)`,
		"open brace":    `label_values(m{agent=~"$agent", pod)`,
		"open paren":    `label_values(m{agent=~"$agent"}, pod`,
		"unclosed text": `label_values(m{agent=~"$agent}, pod)`,
	} {
		if len(queryProblems(q)) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
}

// templateVar is one variable of a dashboard's templating list.
type templateVar struct {
	Name       string `json:"name"`
	Definition string `json:"definition"`
	Query      any    `json:"query"`
}

// queries are the query texts the variable carries: its definition and its query, as a string or an object.
func (v templateVar) queries() []string {
	out := []string{v.Definition}
	switch q := v.Query.(type) {
	case string:
		out = append(out, q)
	case map[string]any:
		if s, ok := q["query"].(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func readTemplateVars(t *testing.T, file string) []templateVar {
	t.Helper()
	var d struct {
		Templating struct {
			List []templateVar `json:"list"`
		} `json:"templating"`
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return d.Templating.List
}

func TestEveryTemplateQueryIsWellFormed(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(chartDir, "dashboards", "*.json"))
	for _, f := range files {
		for _, v := range readTemplateVars(t, f) {
			for _, q := range v.queries() {
				for _, p := range queryProblems(q) {
					t.Errorf("%s variable %s: %q %s", filepath.Base(f), v.Name, q, p)
				}
			}
		}
	}
}
