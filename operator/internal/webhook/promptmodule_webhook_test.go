package webhook

import (
	"context"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	pmBaseNS    = "kubemoot"
	pmRatifyMD  = "ratify.md"
	pmBaseBody  = "---\nuse: turn\nplaceholders: [asker]\nmarker: [\"[RATIFY]\"]\n---\nbase [RATIFY] ${asker}"
	pmSchemaFn  = "advisory.schema.json"
	pmSchemaDoc = `{"required":["technologies","layers"]}`
)

func pm(ns, name, file, use, layer, content string) *aiv1alpha1.PromptModule {
	m := &aiv1alpha1.PromptModule{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
	m.Spec = aiv1alpha1.PromptModuleSpec{File: file, Use: use, Content: content}
	if layer != "" {
		m.Labels = map[string]string{labelLayer: layer}
	}
	return m
}

func promptValidator(t *testing.T) *PromptModuleValidator {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := aiv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		pm(pmBaseNS, "base-ratify", pmRatifyMD, "", "base", pmBaseBody),
		pm(pmBaseNS, "base-advisory", pmSchemaFn, "schema", "base", pmSchemaDoc),
	).Build()
	return &PromptModuleValidator{Base: cli, BaseNamespace: pmBaseNS}
}

func TestPromptModuleWebhookAccepts(t *testing.T) {
	v := promptValidator(t)
	for name, m := range map[string]*aiv1alpha1.PromptModule{
		"a legacy module":                pm("crew", "old", "", "", "", "any content"),
		"a new file":                     pm("crew", "n", "persona.md", "", "crew", "words"),
		"a compatible override":          pm("crew", "o", pmRatifyMD, "", "crew", "---\nuse: turn\nplaceholders: [asker]\nmarker: [\"[RATIFY]\"]\n---\nmine [RATIFY] ${asker}"),
		"a schema with more fields":      pm("crew", "s", pmSchemaFn, "schema", "crew", `{"required":["layers","technologies","extra"]}`),
		"a base module of the same file": pm(pmBaseNS, "b2", pmRatifyMD, "", "base", "---\nuse: turn\n---\nanything"),
	} {
		if _, err := v.ValidateCreate(context.Background(), m); err != nil {
			t.Errorf("%s refused: %v", name, err)
		}
	}
}

func TestPromptModuleWebhookRefuses(t *testing.T) {
	v := promptValidator(t)
	cases := map[string]struct {
		m    *aiv1alpha1.PromptModule
		want string
	}{
		"wrong placeholders": {pm("crew", "a", pmRatifyMD, "", "crew", "---\nuse: turn\nplaceholders: [other]\nmarker: [\"[RATIFY]\"]\n---\nx"), "placeholders"},
		"no markers":         {pm("crew", "b", pmRatifyMD, "", "crew", "---\nuse: turn\nplaceholders: [asker]\n---\n${asker}"), "markers"},
		"undeclared use":     {pm("crew", "j", pmRatifyMD, "", "crew", "---\nuse: turn\nplaceholders: [asker]\nmarker: [\"[RATIFY]\"]\n---\n[RATIFY] ${asker} ${more}"), "uses"},
		"a path":             {pm("crew", "c", "../x.md", "", "crew", "x"), "plain file name"},
		"bad frontmatter":    {pm("crew", "d", "x.md", "", "crew", "---\nname: [\n---\nx"), "frontmatter"},
		"unclosed":           {pm("crew", "e", "x.md", "", "crew", "---\nname: x\n"), "never closes"},
		"drops a field":      {pm("crew", "f", pmSchemaFn, "schema", "crew", `{"required":["layers"]}`), "technologies"},
		"schema not json":    {pm("crew", "g", "own.schema.json", "schema", "crew", "not json"), "JSON"},
		"bad use":            {pm("crew", "h", "x.md", "banana", "crew", "x"), "use"},
		"reserved name":      {pm("crew", "i", "system.txt", "", "crew", "x"), "writes itself"},
	}
	for name, c := range cases {
		_, err := v.ValidateUpdate(context.Background(), nil, c.m)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, c.want)
		}
	}
}

func TestPromptModuleWebhookNeedsTheBaseReader(t *testing.T) {
	v := &PromptModuleValidator{}
	if _, err := v.ValidateCreate(context.Background(), pm("crew", "a", "x.md", "", "crew", "x")); err == nil {
		t.Error("an unwired validator must refuse a file module")
	}
	if _, err := v.ValidateCreate(context.Background(), pm("crew", "a", "", "", "", "x")); err != nil {
		t.Errorf("a legacy module needs no base: %v", err)
	}
	if _, err := v.ValidateDelete(context.Background(), pm("crew", "a", "", "", "", "x")); err != nil {
		t.Error(err)
	}
}

// A module with no spec.file is a system file; asking for another use without a file is refused.
func TestPromptModuleWebhookRefusesAUseWithoutAFile(t *testing.T) {
	v := promptValidator(t)
	for _, use := range []string{"turn", "tool", "schema"} {
		_, err := v.ValidateCreate(context.Background(), pm("crew", "a", "", use, "", "x"))
		if err == nil || !strings.Contains(err.Error(), "needs spec.file") {
			t.Errorf("use %s without a file: err = %v", use, err)
		}
	}
	for _, use := range []string{"", "system"} {
		if _, err := v.ValidateCreate(context.Background(), pm("crew", "a", "", use, "", "x")); err != nil {
			t.Errorf("use %q without a file is a system file: %v", use, err)
		}
	}
}
