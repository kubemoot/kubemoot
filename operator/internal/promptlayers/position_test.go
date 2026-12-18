package promptlayers

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

type joinOrderFixture struct {
	Modules []struct {
		Name  string `json:"name"`
		File  string `json:"file"`
		Layer string `json:"layer"`
		Role  string `json:"role"`
		Order int32  `json:"order"`
	} `json:"modules"`
	Positions map[string]int `json:"positions"`
}

func readJoinOrderFixture(t *testing.T) joinOrderFixture {
	t.Helper()
	raw, err := os.ReadFile("testdata/system-join-order.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx joinOrderFixture
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	return fx
}

// The position layers.json records for a system file is its place in system.txt: the same list makes both.
func TestLayersJSONPositionsMatchTheJoinedSystemText(t *testing.T) {
	fx := readJoinOrderFixture(t)
	modules := make([]Module, 0, len(fx.Modules))
	for _, m := range fx.Modules {
		modules = append(modules, Module{Name: m.Name, File: m.File, Layer: ParseLayer(m.Layer), Role: m.Role, Order: m.Order, Content: "body-" + m.Name})
	}
	res, err := Merge(modules)
	if err != nil {
		t.Fatal(err)
	}
	var sources map[string]Source
	if err := json.Unmarshal([]byte(res.Data[LayersKey]), &sources); err != nil {
		t.Fatal(err)
	}
	for file, want := range fx.Positions {
		if got := sources[file].Position; got != want {
			t.Errorf("%s position = %d, want %d", file, got, want)
		}
	}
	parts := strings.Split(res.Data[SystemKey], "\n\n")
	if len(parts) != len(fx.Positions) {
		t.Fatalf("system.txt has %d parts, want %d: %q", len(parts), len(fx.Positions), res.Data[SystemKey])
	}
	for _, m := range fx.Modules {
		if got := parts[sources[m.File].Position-1]; got != "body-"+m.Name {
			t.Errorf("part %d of system.txt = %q, want the body of %s", sources[m.File].Position, got, m.Name)
		}
	}
}

func TestAFileThatIsNotSystemHasNoPosition(t *testing.T) {
	res, err := Merge([]Module{
		{Name: "sys", File: "s.md", Layer: LayerBase, Content: "system"},
		{Name: "turn", File: "ratify.md", Use: "turn", Layer: LayerBase, Content: turnFile},
	})
	if err != nil {
		t.Fatal(err)
	}
	var sources map[string]Source
	if err := json.Unmarshal([]byte(res.Data[LayersKey]), &sources); err != nil {
		t.Fatal(err)
	}
	if sources["s.md"].Position != 1 || sources["ratify.md"].Position != 0 {
		t.Errorf("positions = %+v", sources)
	}
	if strings.Contains(res.Data[LayersKey], `"position":0`) {
		t.Errorf("a file with no position names none: %s", res.Data[LayersKey])
	}
}
