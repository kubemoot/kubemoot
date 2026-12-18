package controller

import (
	"os"
	"regexp"
	"testing"
)

var descriptionLine = regexp.MustCompile(`(?m)^\s*description: "(A coordinator picks[^"]*)"$`)

// The reference page shows the panel archetype as the chart ships it, so its example description
// is the chart's own, word for word.
func TestPanelDescriptionInTheReferenceMatchesTheChart(t *testing.T) {
	fromChart, err := os.ReadFile("../../chart/kubemoot-operator/archetypes/crew/panel/ARCHETYPE.md")
	if err != nil {
		t.Fatal(err)
	}
	fromDoc, err := os.ReadFile("../../../docs/reference/crewarchetype.md")
	if err != nil {
		t.Fatal(err)
	}
	chart := descriptionLine.FindSubmatch(fromChart)
	doc := descriptionLine.FindSubmatch(fromDoc)
	if chart == nil || doc == nil {
		t.Fatalf("panel description not found: chart %v, doc %v", chart != nil, doc != nil)
	}
	if string(chart[1]) != string(doc[1]) {
		t.Errorf("chart says %q, reference says %q", chart[1], doc[1])
	}
}
