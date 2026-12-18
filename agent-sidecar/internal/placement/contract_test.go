package placement

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// The placement API contract is placement-core/contract/placement-v1.openapi.json, the routes the Java
// service serves. The service's own tests check its routes against the same file. Neither module has an
// OpenAPI library, so the file is read as JSON and its schemas are checked with the JSON Schema library
// the sidecar already uses.
const (
	mimeJSON     = "application/json"
	contractPath = "../../../placement-core/contract/placement-v1.openapi.json"
	contractURL  = "contract.json"
	schemaPrefix = "#/components/schemas/"
)

type contractResponse struct {
	Content map[string]struct {
		Schema struct {
			Ref string `json:"$ref"`
		} `json:"schema"`
	} `json:"content"`
}

type contractOp struct {
	RequestBody struct {
		Content map[string]struct {
			Schema struct {
				Ref string `json:"$ref"`
			} `json:"schema"`
		} `json:"content"`
	} `json:"requestBody"`
	Responses map[string]contractResponse `json:"responses"`
}

type contract struct {
	root    string
	paths   map[string]map[string]contractOp
	schemas map[string]*jsonschema.Schema
}

func loadContract(t testing.TB) *contract {
	t.Helper()
	raw, err := os.ReadFile(contractPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Servers []struct {
			URL string `json:"url"`
		} `json:"servers"`
		Paths      map[string]map[string]contractOp `json:"paths"`
		Components struct {
			Schemas map[string]json.RawMessage `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	parsed, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	comp := jsonschema.NewCompiler()
	if err := comp.AddResource(contractURL, parsed); err != nil {
		t.Fatal(err)
	}
	c := &contract{root: doc.Servers[0].URL, paths: doc.Paths, schemas: map[string]*jsonschema.Schema{}}
	for name := range doc.Components.Schemas {
		s, err := comp.Compile(contractURL + schemaPrefix + name)
		if err != nil {
			t.Fatalf("schema %s: %v", name, err)
		}
		c.schemas[name] = s
	}
	return c
}

// route finds the contract path a request path matches, its method's operation, and ok false when the
// contract has no such route and method. A {name} segment of the contract, and a %s of a format, match any
// one segment.
func (c *contract) route(method, path string) (contractOp, bool) {
	got := strings.Split(strings.TrimPrefix(path, c.root), "/")
	if !strings.HasPrefix(path, c.root+"/") {
		return contractOp{}, false
	}
	for tmpl, ops := range c.paths {
		want := strings.Split(tmpl, "/")
		if segmentsMatch(want, got) {
			op, has := ops[strings.ToLower(method)]
			return op, has
		}
	}
	return contractOp{}, false
}

func segmentsMatch(want, got []string) bool {
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		param := strings.HasPrefix(want[i], "{") || got[i] == "%s"
		if !param && want[i] != got[i] {
			return false
		}
	}
	return true
}

func (c *contract) validate(ref string, data []byte) error {
	name := strings.TrimPrefix(ref, schemaPrefix)
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("not JSON: %w", err)
	}
	return c.schemas[name].Validate(inst)
}

// checkRequest says why a request does not conform: a route or method the contract lacks, or a body its
// schema refuses.
func (c *contract) checkRequest(method, path string, body []byte) error {
	op, ok := c.route(method, path)
	if !ok {
		return fmt.Errorf("the contract has no %s %s", method, path)
	}
	if len(body) == 0 {
		return nil
	}
	return c.validate(op.RequestBody.Content[mimeJSON].Schema.Ref, body)
}

// checkResponse says why an answer does not conform: a status the route does not list, or a body that
// its schema refuses.
func (c *contract) checkResponse(method, path string, status int, body []byte) error {
	op, ok := c.route(method, path)
	if !ok {
		return fmt.Errorf("the contract has no %s %s", method, path)
	}
	resp, listed := op.Responses[strconv.Itoa(status)]
	if !listed {
		return fmt.Errorf("the contract lists no %d for %s %s", status, method, path)
	}
	ref := resp.Content[mimeJSON].Schema.Ref
	if ref == "" || len(body) == 0 {
		return nil
	}
	return c.validate(ref, body)
}

// conforming wraps a stub so the sidecar's calls are held to the contract: a route, method, request body,
// status or answer body the contract lacks fails the test.
func conforming(t testing.TB, c *contract, h http.HandlerFunc) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		var body bytes.Buffer
		_, _ = body.ReadFrom(r.Body)
		if err := c.checkRequest(r.Method, r.URL.EscapedPath(), body.Bytes()); err != nil {
			t.Errorf("the sidecar's request breaks the contract: %v", err)
		}
		r.Body = readCloser{bytes.NewReader(body.Bytes())}
		rec := httptest.NewRecorder()
		h(rec, r)
		if err := c.checkResponse(r.Method, r.URL.EscapedPath(), rec.Code, rec.Body.Bytes()); err != nil {
			t.Errorf("the stub's answer breaks the contract: %v", err)
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}
}

type readCloser struct{ *bytes.Reader }

func (readCloser) Close() error { return nil }

func TestTheContractListsEveryRouteTheServiceServes(t *testing.T) {
	c := loadContract(t)
	for method, path := range map[string]string{
		"POST /place": "/placement/v1/place", "POST /release": "/placement/v1/release",
		"POST /plan": "/placement/v1/threads/t/plan", "POST /take": "/placement/v1/threads/t/take",
		"DELETE /thread": "/placement/v1/threads/t", "POST /waits": "/placement/v1/waits",
		"GET /capacity": "/placement/v1/capacity", "POST /await": "/placement/v1/capacity/await",
		"POST /outcomes": "/placement/v1/outcomes",
	} {
		verb := strings.Fields(method)[0]
		if _, ok := c.route(verb, path); !ok {
			t.Errorf("%s: the contract lacks %s %s", method, verb, path)
		}
	}
}

func TestTheContractRefusesTheRoutesTheSidecarOnceCalled(t *testing.T) {
	c := loadContract(t)
	for _, call := range []struct{ method, path string }{
		{http.MethodGet, "/placement/v1/wait/w1"},
		{http.MethodPost, "/placement/v1/plans"},
		{http.MethodGet, "/placement/v1/place"},
		{http.MethodPost, "/elsewhere/place"},
	} {
		if err := c.checkRequest(call.method, call.path, nil); err == nil {
			t.Errorf("%s %s is not served and must fail the check", call.method, call.path)
		}
	}
}

func TestTheContractRefusesABodyTheServiceWouldNotRead(t *testing.T) {
	c := loadContract(t)
	// The service reads models as objects with a name; a list of names is a 400 there.
	if err := c.checkRequest(http.MethodPost, "/placement/v1/place", []byte(`{"crew":"c","models":["m"]}`)); err == nil {
		t.Error("models as plain names must fail the check")
	}
	if err := c.checkRequest(http.MethodPost, "/placement/v1/place", []byte(`{"crew":"c","models":[{"name":"m"}]}`)); err != nil {
		t.Errorf("models as objects must pass: %v", err)
	}
	if err := c.checkResponse(http.MethodPost, "/placement/v1/place", http.StatusAccepted, nil); err == nil {
		t.Error("a 202 from place is not in the contract")
	}
}

// clientRoutes is every route constant of the client and its value. The test below reads the package's own
// source, so a route constant added without a line here, and so without the contract, fails.
var clientRoutes = map[string]string{
	"routePlace": routePlace, "routeRelease": routeRelease, "routeOutcomes": routeOutcomes, "routeWaits": routeWaits,
	"routeCapacity": routeCapacity, "routeAwait": routeAwait, "routePlan": routePlan,
}

func TestEveryRouteTheClientNamesIsInTheContract(t *testing.T) {
	c := loadContract(t)
	for name, value := range clientRoutes {
		if _, listed := c.anyMethod(value); !listed {
			t.Errorf("%s is %s, which the contract lacks", name, value)
		}
	}
	for _, name := range routeConstantsInSource(t) {
		if _, known := clientRoutes[name]; !known {
			t.Errorf("%s is a route the client names and this test does not check against the contract", name)
		}
	}
}

// routeConstantsInSource lists the constants named route... in the package's non-test files.
func routeConstantsInSource(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, routeNames(file)...)
	}
	if len(names) == 0 {
		t.Fatal("no route constant found in the client source: the check read nothing")
	}
	return names
}

func routeNames(file *ast.File) []string {
	var names []string
	ast.Inspect(file, func(n ast.Node) bool {
		if spec, ok := n.(*ast.ValueSpec); ok {
			for _, id := range spec.Names {
				if strings.HasPrefix(id.Name, "route") {
					names = append(names, id.Name)
				}
			}
		}
		return true
	})
	return names
}

func (c *contract) anyMethod(path string) (contractOp, bool) {
	for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		if op, ok := c.route(m, path); ok {
			return op, true
		}
	}
	return contractOp{}, false
}
