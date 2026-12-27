package promptlayers

import (
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

const turnFile = "---\nname: ratify\nuse: turn\nplaceholders: [asker]\nmarker: [\"[RATIFY]\"]\n---\nBody ${asker}\n"

// merge is Merge for tests that read the files and not the rejections.
func merge(mods []Module) (map[string]string, error) {
	res, err := Merge(mods)
	return res.Data, err
}

func TestValidateFileName(t *testing.T) {
	for _, ok := range []string{"ratify.md", "subcommittee-selection.schema.json", "A_b-1.md"} {
		if err := ValidateFileName(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "a/b.md", "../x.md", "a..b", ".hidden", "sp ace.md", "system.txt", "layers.json", "model-binding.json", strings.Repeat("a", 200)} {
		if ValidateFileName(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestParseFile(t *testing.T) {
	meta, body, err := ParseFile(turnFile)
	if err != nil || body != "Body ${asker}\n" || meta.Use != "turn" || meta.Placeholders[0] != "asker" || meta.Marker[0] != "[RATIFY]" {
		t.Fatalf("meta=%+v body=%q err=%v", meta, body, err)
	}
	_, body, err = ParseFile("DEFINE DOMAIN x\n")
	if err != nil || body != "DEFINE DOMAIN x\n" {
		t.Fatalf("plain file: %q %v", body, err)
	}
	for name, bad := range map[string]string{
		"unclosed":  "---\nname: x\nbody",
		"bad yaml":  "---\nname: [\n---\nbody",
		"bad use":   "---\nuse: banana\n---\nbody",
		"unknown":   "---\nplaceholdrs: [a]\n---\nbody",
		"not a map": "---\n- a\n---\nbody",
	} {
		if _, _, err := ParseFile(bad); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestMergeLegacyModulesJoinByOrderThenName(t *testing.T) {
	out, err := merge([]Module{
		{Name: "b", Order: 20, Content: "B"}, {Name: "z", Order: 10, Content: "Z"}, {Name: "a", Order: 20, Content: "A"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out[SystemKey] != "Z\n\nA\n\nB" {
		t.Fatalf("system.txt = %q", out[SystemKey])
	}
	if len(out) != 2 {
		t.Fatalf("a legacy set writes system.txt and layers.json only: %v", out)
	}
}

func TestMergeLayersReplaceByFileAndJoinByLayer(t *testing.T) {
	out, err := merge([]Module{
		{Name: "crew-a", File: "x.md", Layer: LayerCrew, Content: "crew x"},
		{Name: "base-x", File: "x.md", Layer: LayerBase, Content: "base x"},
		{Name: "base-y", File: "y.md", Layer: LayerBase, Order: 99, Content: "base y"},
		{Name: "agent-z", File: "z.md", Layer: LayerAgent, Order: 1, Content: "agent z"},
		{Name: "moot-m", Layer: LayerMoot, Content: "moot m"},
		{Name: "legacy", Order: 5, Content: "legacy"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "base y\n\nmoot m\n\ncrew x\n\nlegacy\n\nagent z"; out[SystemKey] != want {
		t.Fatalf("system.txt = %q, want %q", out[SystemKey], want)
	}
	var src map[string]Source
	if err := json.Unmarshal([]byte(out[LayersKey]), &src); err != nil {
		t.Fatal(err)
	}
	if src["x.md"].Layer != LayerCrew || src["x.md"].Module != "crew-a" || src["y.md"].Layer != LayerBase {
		t.Fatalf("layers.json = %v", src)
	}
}

func TestMergeKeepsNonSystemFilesAsOwnKeys(t *testing.T) {
	out, err := merge([]Module{
		{Name: "r", File: "ratify.md", Layer: LayerBase, Content: turnFile},
		{Name: "s", File: "a.schema.json", Use: "schema", Layer: LayerBase, Content: `{"required":["a"]}`},
		{Name: "t", File: "t.md", Use: "tool", Layer: LayerBase, Content: "tool text"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out["ratify.md"] != "Body ${asker}\n" || out["a.schema.json"] != `{"required":["a"]}` || out["t.md"] != "tool text" || out[SystemKey] != "" {
		t.Fatalf("data = %v", out)
	}
}

func TestMergeDuplicateInOneLayer(t *testing.T) {
	_, err := merge([]Module{{Name: "a", File: "x.md", Content: "1"}, {Name: "b", File: "x.md", Content: "2"}})
	if err == nil || !strings.Contains(err.Error(), "both give file x.md") {
		t.Fatalf("err = %v", err)
	}
	out, err := merge([]Module{
		{Name: "default", File: "x.md", Default: true, Content: "default"}, {Name: "own", File: "x.md", Content: "own"},
	})
	if err != nil || out[SystemKey] != "own" {
		t.Fatalf("a default yields: %v %v", out, err)
	}
	out, err = merge([]Module{{Name: "own", File: "x.md", Content: "own"}, {Name: "default", File: "x.md", Default: true, Content: "default"}})
	if err != nil || out[SystemKey] != "own" {
		t.Fatalf("a default yields in either order: %v %v", out, err)
	}
}

func TestMergeLeavesOutModulesItCannotRead(t *testing.T) {
	for name, m := range map[string]Module{
		"bad file name":   {Name: "a", File: "../x.md"},
		"bad frontmatter": {Name: "a", File: "x.md", Content: "---\nuse: [\n---\n"},
		"bad use":         {Name: "a", File: "x.md", Use: "nope"},
	} {
		res, err := Merge([]Module{m, {Name: "ok", Content: "fine"}})
		if err != nil || len(res.Rejected) != 1 || res.Rejected[0].Module != "a" || res.Data[SystemKey] != "fine" {
			t.Errorf("%s: rejected = %+v, data = %v, err = %v", name, res.Rejected, res.Data, err)
		}
	}
}

func TestMergeIsDeterministic(t *testing.T) {
	mods := []Module{{Name: "a", File: "a.md", Use: "turn", Content: "A"}, {Name: "b", File: "b.md", Use: "tool", Content: "B"}, {Name: "c", Content: "C"}}
	first, _ := merge(mods)
	for i := 0; i < 20; i++ {
		again, _ := merge(mods)
		if again[LayersKey] != first[LayersKey] || again[SystemKey] != first[SystemKey] {
			t.Fatal("merge differs between runs")
		}
	}
}

func file(t *testing.T, content, use string) File {
	t.Helper()
	f, err := Module{Name: "m", File: "ratify.md", Use: use, Content: content}.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestCheckOverride(t *testing.T) {
	base := file(t, turnFile, "")
	same := file(t, "---\nplaceholders: [asker]\nmarker: [\"[RATIFY]\"]\n---\nOther words [RATIFY] ${asker}", "turn")
	if err := CheckOverride(base, same); err != nil {
		t.Fatalf("a compatible override refused: %v", err)
	}
	for name, content := range map[string]string{
		"declared and never used":      "---\nplaceholders: [asker]\nmarker: [\"[RATIFY]\"]\n---\n[RATIFY] no placeholder here",
		"used and never declared":      "---\nplaceholders: [asker]\nmarker: [\"[RATIFY]\"]\n---\n[RATIFY] ${asker} ${extra}",
		"marker missing from the text": "---\nplaceholders: [asker]\nmarker: [\"[RATIFY]\"]\n---\nno marker here",
		"wrong placeholders":           "---\nplaceholders: [asker, extra]\nmarker: [\"[RATIFY]\"]\n---\nx",
		"missing placeholders":         "---\nmarker: [\"[RATIFY]\"]\n---\nx",
		"wrong marker":                 "---\nplaceholders: [asker]\nmarker: [\"[OTHER]\"]\n---\nx",
	} {
		if CheckOverride(base, file(t, content, "turn")) == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if CheckOverride(base, file(t, "---\nplaceholders: [asker]\nmarker: [\"[RATIFY]\"]\n---\nx", "tool")) == nil {
		t.Error("a different use accepted")
	}
}

func TestCheckOverrideSections(t *testing.T) {
	base := file(t, "<!-- section: header -->\nh\n\n<!-- section: not-posted -->\nn", "tool")
	for name, c := range map[string]struct {
		content string
		ok      bool
	}{
		"every section":            {"<!-- section: not-posted -->\nx\n<!-- section: header -->\ny", true},
		"a section of its own too": {"<!-- section: header -->\n<!-- section: not-posted -->\n<!-- section: mine -->", true},
		"a section missing":        {"<!-- section: header -->\ny", false},
		"no section at all":        {"plain words", false},
	} {
		err := CheckOverride(base, file(t, c.content, "tool"))
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v", name, err)
		}
		if err != nil && !strings.Contains(err.Error(), "lacks the section") {
			t.Errorf("%s: the error does not name the section: %v", name, err)
		}
	}
}

func TestCheckOverrideSchemaRequired(t *testing.T) {
	base := file(t, `{"required":["a","b"],"properties":{}}`, "schema")
	if err := CheckOverride(base, file(t, `{"required":["b","a","c"]}`, "schema")); err != nil {
		t.Fatalf("an extra required field refused: %v", err)
	}
	if err := CheckOverride(base, file(t, `{"required":["a"]}`, "schema")); err == nil || !strings.Contains(err.Error(), `"b"`) {
		t.Fatalf("a dropped field accepted: %v", err)
	}
	if CheckOverride(base, file(t, `not json`, "schema")) == nil {
		t.Error("a document that is not JSON accepted")
	}
}

func TestAModuleThatCannotOverrideIsLeftOutAndTheRestMerge(t *testing.T) {
	res, err := Merge([]Module{
		{Name: "base-r", File: "ratify.md", Layer: LayerBase, Content: "---\nuse: turn\nplaceholders: [asker]\nmarker: [\"[RATIFY]\"]\n---\n[RATIFY] ${asker} base"},
		{Name: "bad-moot", File: "ratify.md", Layer: LayerMoot, Content: "---\nuse: turn\nplaceholders: [asker]\n---\n${asker} no marker"},
		{Name: "broken", File: "x.md", Layer: LayerCrew, Content: "---\nname: [\n---\n"},
		{Name: "fine", File: "persona.md", Layer: LayerCrew, Content: "persona"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rejected) != 2 || res.Rejected[0].Module != "broken" || res.Rejected[1].Module != "bad-moot" {
		t.Fatalf("rejected = %+v", res.Rejected)
	}
	if res.Data["ratify.md"] != "[RATIFY] ${asker} base" || res.Data[SystemKey] != "persona" {
		t.Fatalf("data = %v", res.Data)
	}
}

func TestALegacyModuleNeverReplacesABaseFile(t *testing.T) {
	out, err := merge([]Module{
		{Name: "base-r", File: "ratify.md", Use: "turn", Layer: LayerBase, Content: "base ratify"},
		{Name: "ratify", Layer: LayerCrew, Content: "a persona that happens to be named ratify"},
	})
	if err != nil || out["ratify.md"] != "base ratify" || out[SystemKey] != "a persona that happens to be named ratify" {
		t.Fatalf("data = %v, err = %v", out, err)
	}
	if !strings.Contains(out[LayersKey], `"legacy/ratify.md"`) {
		t.Fatalf("layers.json = %s", out[LayersKey])
	}
}

// Two Kubemoot defaults of one layer and file are a tie: the lower module name stays, whatever the input order.
func TestTwoDefaultsOfOneLayerAndFileTieByModuleName(t *testing.T) {
	a := Module{Name: "a-default", File: "x.md", Default: true, Content: "from a"}
	b := Module{Name: "b-default", File: "x.md", Default: true, Content: "from b"}
	for _, mods := range [][]Module{{a, b}, {b, a}} {
		out, err := merge(mods)
		if err != nil || out[SystemKey] != "from a" {
			t.Fatalf("system = %q, err = %v", out[SystemKey], err)
		}
	}
}

// A legacy module is always a system file, whatever spec.use says: its key has a "/" and a ConfigMap key cannot.
func TestALegacyModuleIsAlwaysSystem(t *testing.T) {
	f, err := Module{Name: "x", Use: "turn", Content: "text"}.Resolve()
	if err != nil || f.Use != UseSystem || f.Body != "text" {
		t.Fatalf("file = %+v, err = %v", f, err)
	}
	out, err := merge([]Module{{Name: "x", Use: "schema", Content: "text"}})
	if err != nil || out[SystemKey] != "text" {
		t.Fatalf("data = %v, err = %v", out, err)
	}
}

// Every key Merge emits can be a ConfigMap key: letters, digits, dash, underscore and dot.
func TestEveryKeyMergeEmitsIsAValidConfigMapKey(t *testing.T) {
	valid := regexp.MustCompile(`^[-._a-zA-Z0-9]+$`)
	out, err := merge([]Module{
		{Name: "base-r", File: "ratify.md", Use: "turn", Layer: LayerBase, Content: "base"},
		{Name: "schema", File: "advisory.schema.json", Use: "schema", Layer: LayerBase, Content: "{}"},
		{Name: "tool", File: "signal-tool.md", Use: "tool", Layer: LayerBase, Content: "t"},
		{Name: "legacy-a", Use: "turn", Content: "a"},
		{Name: "ratify", Content: "b"},
		{Name: "weird name/with.slash", Content: "c"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for k := range out {
		if !valid.MatchString(k) {
			t.Errorf("key %q is not a valid ConfigMap key", k)
		}
	}
}

func TestParseLayerKnowsTheArchetypeLayers(t *testing.T) {
	for label, want := range map[string]Layer{
		"base": LayerBase, "moot-archetype": LayerMootArchetype, "moot": LayerMoot,
		"crew-archetype": LayerCrewArchetype, "crew": LayerCrew, "agent": LayerAgent, "": LayerCrew, "nonsense": LayerCrew,
	} {
		if got := ParseLayer(label); got != want {
			t.Errorf("ParseLayer(%q) = %q, want %q", label, got, want)
		}
	}
}

func TestMergeOrdersBaseMootArchetypeMootCrewArchetypeCrewAgent(t *testing.T) {
	out, err := merge([]Module{
		{Name: "m-agent", File: "a.md", Layer: LayerAgent, Content: "agent"},
		{Name: "m-crew", File: "c.md", Layer: LayerCrew, Content: "crew"},
		{Name: "m-carch", File: "ca.md", Layer: LayerCrewArchetype, Content: "crew archetype"},
		{Name: "m-moot", File: "m.md", Layer: LayerMoot, Content: "moot"},
		{Name: "m-march", File: "ma.md", Layer: LayerMootArchetype, Content: "moot archetype"},
		{Name: "m-base", File: "b.md", Layer: LayerBase, Content: "base"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "base\n\nmoot archetype\n\nmoot\n\ncrew archetype\n\ncrew\n\nagent"; out[SystemKey] != want {
		t.Fatalf("system.txt = %q, want %q", out[SystemKey], want)
	}
}

func TestMergeEachLayerReplacesTheOneBelowByFileName(t *testing.T) {
	layers := []Layer{LayerBase, LayerMootArchetype, LayerMoot, LayerCrewArchetype, LayerCrew, LayerAgent}
	for i := 1; i < len(layers); i++ {
		out, err := merge([]Module{
			{Name: "high", File: "x.md", Layer: layers[i], Content: "high"},
			{Name: "low", File: "x.md", Layer: layers[i-1], Content: "low"},
		})
		if err != nil || out[SystemKey] != "high" {
			t.Errorf("%s over %s: system.txt = %q, err %v", layers[i], layers[i-1], out[SystemKey], err)
		}
	}
}

func TestMergeARoleFileReplacesARolelessFileOfTheSameArchetypeLayer(t *testing.T) {
	res, err := Merge([]Module{
		{Name: "general", File: "x.md", Layer: LayerCrewArchetype, Content: "general"},
		{Name: "coordinator", File: "x.md", Layer: LayerCrewArchetype, Role: "coordinator", Content: "role"},
		{Name: "plain", File: "y.md", Layer: LayerCrewArchetype, Content: "plain"},
		{Name: "crew", File: "z.md", Layer: LayerCrew, Content: "crew"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "plain\n\nrole\n\ncrew"; res.Data[SystemKey] != want {
		t.Fatalf("system.txt = %q, want %q", res.Data[SystemKey], want)
	}
	var sources map[string]Source
	if err := json.Unmarshal([]byte(res.Data[LayersKey]), &sources); err != nil {
		t.Fatal(err)
	}
	if s := sources["x.md"]; s.Role != "coordinator" || s.Layer != LayerCrewArchetype || sources["y.md"].Role != "" {
		t.Errorf("layers.json = %+v", sources)
	}
	if strings.Contains(res.Data[LayersKey], `"role":""`) {
		t.Errorf("a file with no role names none: %s", res.Data[LayersKey])
	}
}

func TestMergeTwoRoleFilesOfOneNameInOneRoleFail(t *testing.T) {
	_, err := Merge([]Module{
		{Name: "one", File: "x.md", Layer: LayerCrewArchetype, Role: "coordinator", Content: "1"},
		{Name: "two", File: "x.md", Layer: LayerCrewArchetype, Role: "coordinator", Content: "2"},
	})
	if err == nil {
		t.Fatal("two role files with one name in one layer must fail, not pick one")
	}
}

func TestParseFileReadsTheSignalsAFileNames(t *testing.T) {
	meta, body, err := ParseFile("---\nsignals: [agree, block]\n---\nVote.")
	if err != nil || body != "Vote." || len(meta.Signals) != 2 || meta.Signals[1] != "block" {
		t.Fatalf("meta %+v body %q err %v", meta, body, err)
	}
}

func TestUndeclaredSignals(t *testing.T) {
	cases := map[string]struct {
		named, declared, want []string
	}{
		"all declared":      {[]string{"A", "B"}, []string{"B", "A", "C"}, nil},
		"one missing":       {[]string{"A", "X"}, []string{"A"}, []string{"X"}},
		"none declared":     {[]string{"A"}, nil, []string{"A"}},
		"named twice":       {[]string{"X", "X"}, []string{"A"}, []string{"X"}},
		"order is as named": {[]string{"Z", "Y"}, nil, []string{"Z", "Y"}},
		"names none":        {nil, []string{"A"}, nil},
	}
	for name, c := range cases {
		if got := UndeclaredSignals(c.named, c.declared); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}
