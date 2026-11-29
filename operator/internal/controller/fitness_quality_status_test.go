package controller

import (
	"encoding/json"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	qualityTestWork     = "fact-check"
	qualityTestScenario = "peer-errors"
	qualityTestPlain    = "untested-scenario"
)

func TestLoadQualityReadsTheRunnersAnnotation(t *testing.T) {
	cf := &kubemootv1alpha1.CrewFitness{}
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{
		fitnessQualityAnnotation: `{"work":"fact-check","builds":["hf:m@r"],"right":true,"recorded":true}`,
	}}}
	loadQuality(cf, job)
	q := cf.Status.Quality
	if q == nil || q.Work != qualityTestWork || !q.Right || !q.Recorded || len(q.Builds) != 1 {
		t.Fatalf("quality = %+v", q)
	}

	for name, annotations := range map[string]map[string]string{
		"no annotation": nil,
		"unreadable":    {fitnessQualityAnnotation: "{"},
		"no work":       {fitnessQualityAnnotation: `{"recorded":true}`},
	} {
		empty := &kubemootv1alpha1.CrewFitness{}
		loadQuality(empty, &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Annotations: annotations}})
		if empty.Status.Quality != nil {
			t.Errorf("%s: status.quality = %+v, want none", name, empty.Status.Quality)
		}
	}
}

func TestScenarioRowCountsQualityEvidence(t *testing.T) {
	scripts := []kubemootv1alpha1.SuiteScript{{TestRef: qualityTestScenario}, {TestRef: qualityTestPlain}}
	recorded := &kubemootv1alpha1.CrewFitnessQuality{Work: qualityTestWork, Recorded: true}
	missed := &kubemootv1alpha1.CrewFitnessQuality{Work: qualityTestWork, Note: "no model build is known"}
	results := []IterationResult{
		{Scenario: qualityTestScenario, Phase: kubemootv1alpha1.CrewFitnessPhasePassed, Quality: recorded},
		{Scenario: qualityTestScenario, Phase: kubemootv1alpha1.CrewFitnessPhaseFailed, Quality: recorded},
		{Scenario: qualityTestScenario, Phase: kubemootv1alpha1.CrewFitnessPhasePassed, Quality: missed},
		{Scenario: qualityTestPlain, Phase: kubemootv1alpha1.CrewFitnessPhasePassed},
	}
	rows := scenarioResults(scripts, results)
	if rows[0].Tests != qualityTestWork || rows[0].QualityRecorded != 2 || rows[0].QualityUnrecorded != 1 {
		t.Errorf("peer-errors row = %+v", rows[0])
	}
	if rows[1].Tests != "" || rows[1].QualityRecorded != 0 || rows[1].QualityUnrecorded != 0 {
		t.Errorf("a scenario that tests no work must carry no quality counts: %+v", rows[1])
	}
}

func TestTranscriptCarriesTheQualityRecord(t *testing.T) {
	suite := &kubemootv1alpha1.CrewFitnessSuite{}
	suite.Spec.Scripts = []kubemootv1alpha1.SuiteScript{{TestRef: qualityTestScenario}}
	doc, _ := json.Marshal(map[string]any{
		"assertions": []map[string]any{{"raw": "a", "passed": true, "message": "m"}},
		"quality":    kubemootv1alpha1.CrewFitnessQuality{Work: qualityTestWork, Right: true, Note: "no model build is known"},
	})
	res, ok := iterationFromTranscript(suite, "ns/suite/run/s0-i0.json", doc)
	if !ok || res.Quality == nil || res.Quality.Work != qualityTestWork || res.Quality.Recorded {
		t.Fatalf("result = %+v ok=%v", res, ok)
	}
}
