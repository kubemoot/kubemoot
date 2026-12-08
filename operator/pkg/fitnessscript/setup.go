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

package fitnessscript

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"sigs.k8s.io/yaml"
)

// A scenario declares the situation it is judged against in a SETUP block of its ADL: ordered
// steps, each applying Kubernetes manifests and then waiting for a stated condition on an object.
// The shape follows Chainsaw's test steps (an apply operation, a wait operation with a condition
// and a timeout), written as ADL so the scenario stays one file:
//
//	SETUP
//	  STEP healthy
//	    APPLY
//	      apiVersion: apps/v1
//	      kind: Deployment
//	      metadata: {name: web}
//	      ...
//	    WAIT Deployment/web FOR Available=True
//	  STEP breaking-change
//	    APPLY
//	      <the same Deployment, changed>
//	    WAIT Pod -l rev=broken FOR Ready=False TIMEOUT 3m
//
// The block ends at the first line that is not indented. Fixtures live only in the trial's
// sandbox namespace, which the operator creates: a manifest names no namespace (or the
// placeholder), and only the kinds of the allowlist below are accepted, so a cluster-scoped
// object, another namespace, an RBAC object or a Secret is refused here, before anything runs.
const (
	// SandboxPlaceholder stands for the trial's sandbox namespace in a scenario's question, its
	// judge reference and its manifests; the runner and the operator replace it with the name.
	SandboxPlaceholder = "${SANDBOX}"

	// DefaultSetupTimeout is the safety net of a WAIT that states no TIMEOUT. The wait ends on the
	// object's state; the timeout only ends a wait whose state never comes.
	DefaultSetupTimeout = 5 * time.Minute
	// MaxSetupTimeout is the longest TIMEOUT a WAIT may state.
	MaxSetupTimeout = 30 * time.Minute

	maxSetupSteps     = 16
	maxSetupManifests = 64
	maxManifestBytes  = 64 * 1024

	apiV1      = "v1"
	apiAppsV1  = "apps/v1"
	apiBatchV1 = "batch/v1"

	setupKeyword = "SETUP"
	stepKeyword  = "STEP"
	applyKeyword = "APPLY"
	waitKeyword  = "WAIT"
)

// fixtureKinds is the allowlist of fixture kinds: namespaced workload and configuration kinds only,
// each with the one apiVersion it is accepted under. Nothing that grants access (RBAC, a Secret, a
// ServiceAccount) and nothing cluster-scoped is a fixture.
// fixture-kinds:begin
var fixtureKinds = map[string]string{
	"ConfigMap":   apiV1,
	"CronJob":     apiBatchV1,
	"DaemonSet":   apiAppsV1,
	"Deployment":  apiAppsV1,
	"Job":         apiBatchV1,
	"Pod":         apiV1,
	"Service":     apiV1,
	"StatefulSet": apiAppsV1,
}

// fixture-kinds:end

// clusterScopedKinds are named only to give a refusal its cause: a kind of this list is cluster-scoped.
var clusterScopedKinds = map[string]bool{
	"APIService": true, "ClusterRole": true, "ClusterRoleBinding": true, "CustomResourceDefinition": true,
	"IngressClass": true, "MutatingWebhookConfiguration": true, "Namespace": true, "Node": true,
	"PersistentVolume": true, "PriorityClass": true, "StorageClass": true,
	"ValidatingWebhookConfiguration": true,
}

// FixtureAPIVersion is the apiVersion a fixture kind is accepted under, false for a kind that is not
// an allowed fixture.
func FixtureAPIVersion(kind string) (string, bool) {
	v, ok := fixtureKinds[kind]
	return v, ok
}

// FixtureKinds lists the allowed fixture kinds, sorted.
func FixtureKinds() []string {
	kinds := make([]string, 0, len(fixtureKinds))
	for k := range fixtureKinds {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	return kinds
}

// SetupOpKind says what a setup operation does.
type SetupOpKind int

const (
	// SetupApply applies manifests: creates the objects, or changes ones a step applied before.
	SetupApply SetupOpKind = iota
	// SetupWaitFor waits for a condition on an object, or on every object a selector matches.
	SetupWaitFor
)

// SetupManifest is one object a step applies. Raw is its YAML with the placeholder still in it.
type SetupManifest struct {
	APIVersion string
	Kind       string
	Name       string
	Raw        string
}

// SetupWait is the state a WAIT stands on: the object, or the objects a label selector matches (at
// least one must exist and every one must satisfy the condition), and the condition they must show.
type SetupWait struct {
	APIVersion string
	Kind       string
	// Name is the object waited on; empty when Selector is set.
	Name string
	// Selector is a label selector ("app=web,rev=broken"); empty when Name is set.
	Selector string
	// ConditionType and ConditionStatus are a status condition, for example Available and True.
	ConditionType   string
	ConditionStatus string
	// Timeout is the safety net: the wait fails the trial if the state has not come in this long.
	Timeout time.Duration
}

// SetupOp is one operation of the setup, in order. Step names the step it belongs to.
type SetupOp struct {
	Step      string
	Kind      SetupOpKind
	Manifests []SetupManifest
	Wait      SetupWait
}

// Describe is a short phrase for the operation, for a status message.
func (o SetupOp) Describe() string {
	if o.Kind == SetupApply {
		names := make([]string, len(o.Manifests))
		for i, m := range o.Manifests {
			names[i] = m.Kind + "/" + m.Name
		}
		return "apply " + strings.Join(names, ", ")
	}
	w := o.Wait
	target := w.Kind + "/" + w.Name
	if w.Selector != "" {
		target = w.Kind + " -l " + w.Selector
	}
	return fmt.Sprintf("wait for %s %s=%s", target, w.ConditionType, w.ConditionStatus)
}

// setupLine is one non-blank line of a SETUP block with its indentation.
type setupLine struct {
	n      int
	indent int
	text   string
}

// splitSetup removes the SETUP block from the scenario. It returns the scenario without the block
// and the block's lines (the SETUP line excluded); found is false when the scenario has none.
func splitSetup(content string) (rest string, block []string, found bool) {
	var kept []string
	inBlock := false
	for _, raw := range strings.Split(content, "\n") {
		t := strings.TrimRight(raw, " \t\r")
		switch {
		case !inBlock && strings.TrimSpace(t) == setupKeyword && !startsIndented(t):
			inBlock, found = true, true
		case inBlock && endsSetup(t):
			inBlock = false
			kept = append(kept, raw)
		case inBlock:
			block = append(block, t)
		default:
			kept = append(kept, raw)
		}
	}
	return strings.Join(kept, "\n"), block, found
}

func startsIndented(s string) bool { return s != "" && (s[0] == ' ' || s[0] == '\t') }

// endsSetup is true for the first line that is neither blank nor indented nor a column-0 comment.
func endsSetup(t string) bool {
	return t != "" && !startsIndented(t) && !strings.HasPrefix(t, "#")
}

// ParseSetup reads a SETUP block (its lines, without the SETUP line) into ordered operations, and
// refuses everything a fixture may not be. Every problem found is returned, joined.
func ParseSetup(block []string) ([]SetupOp, error) {
	lines, err := setupLines(block)
	if err != nil {
		return nil, err
	}
	p := &setupParser{}
	for _, l := range lines {
		p.consume(l)
	}
	p.finish()
	return p.ops, errors.Join(p.errs...)
}

// setupLines drops blank and comment lines and measures indentation; a tab is refused as YAML does.
func setupLines(block []string) ([]setupLine, error) {
	var out []setupLine
	for i, raw := range block {
		if strings.Contains(raw, "\t") {
			return nil, fmt.Errorf("SETUP line %d: a tab; indent with spaces", i+1)
		}
		out = append(out, setupLine{n: i + 1, indent: len(raw) - len(strings.TrimLeft(raw, " ")), text: raw})
	}
	return out, nil
}

// setupParser walks the block's lines once.
type setupParser struct {
	ops  []SetupOp
	errs []error

	stepIndent, opIndent int
	step                 string
	steps                map[string]bool
	body                 []string // lines of the APPLY being read
	bodyIndent           int
	applying             bool
	manifestCount        int
}

func (p *setupParser) fail(l setupLine, format string, args ...any) {
	p.errs = append(p.errs, fmt.Errorf("SETUP line %d: %s", l.n, fmt.Sprintf(format, args...)))
}

// consume reads one line: a blank line only matters inside an APPLY body, where it stays.
func (p *setupParser) consume(l setupLine) {
	t := strings.TrimSpace(l.text)
	if t == "" {
		if p.applying {
			p.body = append(p.body, "")
		}
		return
	}
	if p.applying && l.indent > p.opIndent {
		p.body = append(p.body, l.text)
		return
	}
	p.flushApply(l)
	if !strings.HasPrefix(t, "#") {
		p.structure(l, t)
	}
}

// structure reads a STEP line or an operation of the current step.
func (p *setupParser) structure(l setupLine, t string) {
	if p.steps == nil {
		p.stepIndent = l.indent
	}
	switch {
	case l.indent == p.stepIndent:
		p.openStep(l, t)
	case p.step == "":
		p.fail(l, "an operation outside a STEP")
	default:
		p.operation(l, t)
	}
}

// openStep reads a "STEP <name>" line.
func (p *setupParser) openStep(l setupLine, t string) {
	name, ok := strings.CutPrefix(t, stepKeyword+" ")
	name = strings.TrimSpace(name)
	switch {
	case !ok || name == "":
		p.fail(l, "expected STEP <name>, got %q", t)
		return
	case !validStepName(name):
		p.fail(l, "step name %q: use letters, digits, - and _", name)
	case p.steps[name]:
		p.fail(l, "step %q is declared twice", name)
	}
	if p.steps == nil {
		p.steps = map[string]bool{}
	}
	p.steps[name] = true
	if len(p.steps) > maxSetupSteps {
		p.fail(l, "more than %d steps", maxSetupSteps)
	}
	p.step, p.opIndent = name, 0
}

func validStepName(s string) bool {
	for _, r := range s {
		word := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_'
		if !word {
			return false
		}
	}
	return true
}

// operation reads an APPLY or WAIT line of the current step.
func (p *setupParser) operation(l setupLine, t string) {
	if p.opIndent == 0 {
		p.opIndent = l.indent
	}
	if l.indent != p.opIndent {
		p.fail(l, "unexpected indentation")
		return
	}
	switch {
	case t == applyKeyword:
		p.applying, p.body, p.bodyIndent = true, nil, 0
	case strings.HasPrefix(t, waitKeyword+" "):
		w, err := parseWait(strings.TrimPrefix(t, waitKeyword+" "))
		if err != nil {
			p.fail(l, "%v", err)
			return
		}
		p.ops = append(p.ops, SetupOp{Step: p.step, Kind: SetupWaitFor, Wait: w})
	default:
		p.fail(l, "expected APPLY or WAIT, got %q", t)
	}
}

// flushApply ends the APPLY being read, turning its body into manifests.
func (p *setupParser) flushApply(l setupLine) {
	if !p.applying {
		return
	}
	p.applying = false
	manifests, err := parseManifests(dedent(p.body))
	if err != nil {
		p.fail(l, "APPLY in step %q: %v", p.step, err)
		return
	}
	p.manifestCount += len(manifests)
	if p.manifestCount > maxSetupManifests {
		p.fail(l, "more than %d manifests", maxSetupManifests)
	}
	p.ops = append(p.ops, SetupOp{Step: p.step, Kind: SetupApply, Manifests: manifests})
}

// finish ends a trailing APPLY and refuses an empty block.
func (p *setupParser) finish() {
	p.flushApply(setupLine{n: 0})
	if len(p.ops) == 0 && len(p.errs) == 0 {
		p.errs = append(p.errs, errors.New("SETUP declares no operation"))
	}
}

// dedent removes the common leading spaces of the body's lines.
func dedent(lines []string) string {
	min := -1
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		if n := len(l) - len(strings.TrimLeft(l, " ")); min < 0 || n < min {
			min = n
		}
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		if len(l) >= min && min > 0 {
			l = l[min:]
		}
		out[i] = l
	}
	return strings.Join(out, "\n")
}

// parseManifests splits a YAML stream on "---" lines and checks every document.
func parseManifests(body string) ([]SetupManifest, error) {
	var out []SetupManifest
	var errs []error
	for _, doc := range splitYAMLDocs(body) {
		if strings.TrimSpace(doc) == "" {
			continue
		}
		m, err := checkManifest(doc)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, m)
	}
	if len(out) == 0 && len(errs) == 0 {
		errs = append(errs, errors.New("APPLY holds no manifest"))
	}
	return out, errors.Join(errs...)
}

func splitYAMLDocs(body string) []string {
	var docs []string
	var cur []string
	for _, l := range strings.Split(body, "\n") {
		if isDocumentSeparator(l) {
			docs = append(docs, strings.Join(cur, "\n"))
			cur = nil
			continue
		}
		cur = append(cur, l)
	}
	return append(docs, strings.Join(cur, "\n"))
}

// isDocumentSeparator is a YAML "---" line, which may carry a comment ("--- # the service").
func isDocumentSeparator(l string) bool {
	rest, ok := strings.CutPrefix(l, "---")
	rest = strings.TrimSpace(rest)
	return ok && (rest == "" || strings.HasPrefix(rest, "#"))
}

// manifestHead is the part of a manifest the parser reads.
type manifestHead struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Metadata   struct {
		Name            string   `json:"name"`
		Namespace       string   `json:"namespace"`
		Finalizers      []string `json:"finalizers"`
		OwnerReferences []any    `json:"ownerReferences"`
	} `json:"metadata"`
}

// checkManifest refuses a document that is not a namespaced fixture of the sandbox.
func checkManifest(doc string) (SetupManifest, error) {
	if len(doc) > maxManifestBytes {
		return SetupManifest{}, fmt.Errorf("a manifest of %d bytes; the limit is %d", len(doc), maxManifestBytes)
	}
	var h manifestHead
	if err := yaml.UnmarshalStrict([]byte(doc), &h); err != nil {
		// Unknown fields are the body of the object; only a document that is not a mapping fails here.
		if err2 := yaml.Unmarshal([]byte(doc), &h); err2 != nil {
			return SetupManifest{}, fmt.Errorf("a manifest that is not valid YAML: %v", err2)
		}
	}
	m := SetupManifest{APIVersion: h.APIVersion, Kind: h.Kind, Name: h.Metadata.Name, Raw: doc}
	if err := checkHead(h); err != nil {
		return SetupManifest{}, err
	}
	var body map[string]any
	if err := yaml.Unmarshal([]byte(doc), &body); err != nil {
		return SetupManifest{}, fmt.Errorf("a manifest that is not valid YAML: %v", err)
	}
	if image, found := unpinnedImage(h.Kind, body); found {
		return SetupManifest{}, fmt.Errorf("%s/%s runs image %q, which is not pinned by digest; "+
			"write name:tag@sha256:<64 hex digits>", h.Kind, h.Metadata.Name, image)
	}
	return m, nil
}

// digestPinned matches an image reference that ends in a sha256 digest.
var digestPinned = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)

// podSpecPath is where each fixture kind keeps its pod spec. A ConfigMap or a Service holds none, so an
// "image" key in its data is text and never checked.
var podSpecPath = map[string][]string{
	"Pod":         {fieldSpec},
	"Deployment":  templateSpec,
	"StatefulSet": templateSpec,
	"DaemonSet":   templateSpec,
	"Job":         templateSpec,
	"CronJob":     {fieldSpec, "jobTemplate", fieldSpec, fieldTemplate, fieldSpec},
}

const (
	fieldSpec     = "spec"
	fieldTemplate = "template"
)

var templateSpec = []string{fieldSpec, fieldTemplate, fieldSpec}

// containerLists are the pod spec fields that hold containers.
var containerLists = []string{"containers", "initContainers", "ephemeralContainers"}

// unpinnedImage finds a container image of the manifest's pod spec that is not pinned by digest. It
// reports found, so an empty image counts.
func unpinnedImage(kind string, body map[string]any) (string, bool) {
	var node any = body
	for _, key := range podSpecPath[kind] {
		m, ok := node.(map[string]any)
		if !ok {
			return "", false
		}
		node = m[key]
	}
	spec, ok := node.(map[string]any)
	if !ok {
		return "", false
	}
	for _, list := range containerLists {
		cs, _ := spec[list].([]any)
		for _, c := range cs {
			if m, ok := c.(map[string]any); ok {
				if img, _ := m["image"].(string); !digestPinned.MatchString(img) {
					return img, true
				}
			}
		}
	}
	return "", false
}

func checkHead(h manifestHead) error {
	if err := checkKind(h); err != nil {
		return err
	}
	switch {
	case h.Metadata.Name == "":
		return fmt.Errorf("%s needs metadata.name (a generated name cannot be waited on or asked about)", h.Kind)
	case len(h.Metadata.Finalizers) > 0 || len(h.Metadata.OwnerReferences) > 0:
		return fmt.Errorf("%s/%s sets metadata.finalizers or metadata.ownerReferences; a fixture holds nothing "+
			"back from the sandbox's deletion and is owned by nothing", h.Kind, h.Metadata.Name)
	case h.Metadata.Namespace != "" && h.Metadata.Namespace != SandboxPlaceholder:
		return fmt.Errorf("%s/%s names namespace %q; a fixture lives only in the sandbox namespace: "+
			"leave metadata.namespace out or use %s", h.Kind, h.Metadata.Name, h.Metadata.Namespace, SandboxPlaceholder)
	}
	return nil
}

// checkKind refuses a manifest whose kind is cluster-scoped or outside the allowlist, or whose
// apiVersion is not the one the kind is accepted under.
func checkKind(h manifestHead) error {
	switch {
	case h.Kind == "" || h.APIVersion == "":
		return errors.New("a manifest needs apiVersion and kind")
	case clusterScopedKinds[h.Kind]:
		return fmt.Errorf("%s is cluster-scoped; a fixture lives only in the sandbox namespace", h.Kind)
	}
	want, ok := fixtureKinds[h.Kind]
	switch {
	case !ok:
		return fmt.Errorf("%s is not a fixture kind (allowed: %s)", h.Kind, strings.Join(FixtureKinds(), ", "))
	case h.APIVersion != want:
		return fmt.Errorf("%s uses apiVersion %s; a fixture %s is %s", h.Kind, h.APIVersion, h.Kind, want)
	}
	return nil
}

// parseWait reads "<Kind>/<name>|<Kind> -l <selector> FOR <Type>=<Status> [TIMEOUT <duration>]".
func parseWait(s string) (SetupWait, error) {
	fields := strings.Fields(s)
	w := SetupWait{Timeout: DefaultSetupTimeout}
	if len(fields) < 3 {
		return w, fmt.Errorf("expected WAIT <Kind>/<name> FOR <Condition>=<Status>, got %q", s)
	}
	rest, err := parseWaitTarget(&w, fields)
	if err != nil {
		return w, err
	}
	return w, parseWaitCondition(&w, rest)
}

// parseWaitTarget reads the object or selector and returns the fields after it.
func parseWaitTarget(w *SetupWait, fields []string) ([]string, error) {
	kind, name, byName := strings.Cut(fields[0], "/")
	w.Kind = kind
	apiVersion, ok := fixtureKinds[kind]
	if !ok {
		if clusterScopedKinds[kind] {
			return nil, fmt.Errorf("WAIT on %s: cluster-scoped; a fixture lives only in the sandbox namespace", kind)
		}
		return nil, fmt.Errorf("WAIT on %s: not a fixture kind (allowed: %s)", kind, strings.Join(FixtureKinds(), ", "))
	}
	w.APIVersion = apiVersion
	if byName {
		if name == "" || strings.Contains(name, "/") {
			return nil, fmt.Errorf("WAIT target %q: expected <Kind>/<name>", fields[0])
		}
		w.Name = name
		return fields[1:], nil
	}
	if len(fields) < 3 || fields[1] != "-l" {
		return nil, fmt.Errorf("WAIT target %q: expected <Kind>/<name> or <Kind> -l <selector>", fields[0])
	}
	w.Selector = fields[2]
	return fields[3:], nil
}

// parseWaitCondition reads "FOR <Type>=<Status> [TIMEOUT <duration>]".
func parseWaitCondition(w *SetupWait, rest []string) error {
	if len(rest) < 2 || rest[0] != "FOR" {
		return errors.New("WAIT needs FOR <Condition>=<Status> after its target")
	}
	typ, status, ok := strings.Cut(rest[1], "=")
	if !ok || typ == "" {
		return fmt.Errorf("condition %q: expected <Type>=<True|False|Unknown>", rest[1])
	}
	status, ok = normalizeStatus(status)
	if !ok {
		return fmt.Errorf("condition %q: the status is True, False or Unknown", rest[1])
	}
	w.ConditionType, w.ConditionStatus = typ, status
	switch len(rest) {
	case 2:
		return nil
	case 4:
		if rest[2] == "TIMEOUT" {
			return parseWaitTimeout(w, rest[3])
		}
	}
	return fmt.Errorf("unexpected %q after the condition; only TIMEOUT <duration> may follow", strings.Join(rest[2:], " "))
}

func normalizeStatus(s string) (string, bool) {
	switch strings.ToLower(s) {
	case "true":
		return "True", true
	case "false":
		return "False", true
	case "unknown":
		return "Unknown", true
	}
	return "", false
}

func parseWaitTimeout(w *SetupWait, s string) error {
	d, err := time.ParseDuration(s)
	if err != nil || d < time.Second || d > MaxSetupTimeout {
		return fmt.Errorf("TIMEOUT %q: a duration from 1s to %s", s, MaxSetupTimeout)
	}
	w.Timeout = d
	return nil
}

// ExpandSandbox replaces the placeholder with the sandbox namespace's name.
func ExpandSandbox(s, sandbox string) string {
	return strings.ReplaceAll(s, SandboxPlaceholder, sandbox)
}
