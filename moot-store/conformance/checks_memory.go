package conformance

import (
	"net/http"
	"strings"
	"testing"
)

const (
	statusMerged   = "merged"
	statusReplaced = "replaced"
	textDNSNote    = "the resolver caches answers for sixty seconds"
	textXFact      = "x fact"
)

// put writes a fact as the caller, expects the store to answer, and returns the answer.
func (r *rig) put(token string, scope obj, id, text, conv string) obj {
	r.t.Helper()
	return r.want(http.StatusOK, token, pathWrite, writeBody(scope, id, text, conv, ""))
}

func checkWriteStatuses(t testing.TB, r *rig) {
	a := r.cfg.CrewA
	scope, id := crewScope(a.Crew), r.name("f")
	steps := []struct{ text, want string }{
		{textDNSNote, statusAccepted},
		{textDNSNote, statusMerged},
		{"the resolver caches answers for ninety seconds", statusReplaced},
	}
	for _, s := range steps {
		if got := r.put(a.Token, scope, id, s.text, "c1")[kStatus]; got != s.want {
			t.Errorf("writing %q: status %v, want %s", s.text, got, s.want)
		}
	}
	body := writeBody(scope, r.name("g"), "the ingress class is nginx", "c1", "")
	body[kFact].(obj)["attributes"] = obj{"topic": "ingress", "learnedBy": "network-agent"}
	r.want(http.StatusOK, a.Token, pathWrite, body)
	hits := list(r.want(http.StatusOK, a.Token, pathRecall, recallBody(scope, "ingress", 5)), kHits)
	if len(hits) == 0 {
		t.Fatal("a written fact is not recalled by its words")
	}
	attrs, _ := factOf(hits[0])["attributes"].(obj)
	if attrs["learnedBy"] != "network-agent" || attrs["topic"] != "ingress" {
		t.Errorf("attributes do not round trip: %v", attrs)
	}
}

func checkWriteModes(t testing.TB, r *rig) {
	a := r.cfg.CrewA
	scope, id := crewScope(a.Crew), r.name("m")
	withMode := func(mode, id, text string) obj {
		b := writeBody(scope, id, text, "c1", "")
		b[kMode] = mode
		return b
	}
	r.want(http.StatusNotFound, a.Token, pathWrite, withMode("edit", id, "edit of a fact nobody holds"))
	r.want(http.StatusOK, a.Token, pathWrite, withMode("add", id, "the first text"))
	r.want(http.StatusConflict, a.Token, pathWrite, withMode("add", id, "add over a live fact"))
	r.want(http.StatusBadRequest, a.Token, pathWrite, withMode("upsert", id, "a mode nobody defined"))
	edited := r.want(http.StatusOK, a.Token, pathWrite, withMode("edit", id, "the edited text"))
	if got := edited[kStatus]; got != statusReplaced {
		t.Errorf("an edit of a live fact: status %v, want %s", got, statusReplaced)
	}
}

// dataCase is a write the data rule decides: the answer's status, and for a refusal that is not an error
// the status member of its body.
type dataCase struct {
	name  string
	who   string
	body  obj
	want  int
	state string
}

func checkDataRule(t testing.TB, r *rig) {
	a, op := r.cfg.CrewA, r.cfg.Operator
	scope, id := crewScope(a.Crew), r.name("d")
	secret := "the deploy token is ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	many := obj{}
	for i := 0; i < 17; i++ {
		many[strings.Repeat("k", i+1)] = "v"
	}
	tooMany := writeBody(scope, id, textXFact, "c1", "")
	tooMany[kFact].(obj)["attributes"] = many
	cases := []dataCase{
		{"a fact with no conversation", a.Token, writeBody(scope, id, textXFact, "", ""), http.StatusBadRequest, ""},
		{"a credential in the text", a.Token, writeBody(scope, id, secret, "c1", ""), http.StatusOK, statusRejected},
		{"an empty id", a.Token, writeBody(scope, "", textXFact, "c1", ""), http.StatusBadRequest, ""},
		{"an empty text", a.Token, writeBody(scope, id, "  ", "c1", ""), http.StatusBadRequest, ""},
		{"a text over 8 KiB", a.Token, writeBody(scope, id, strings.Repeat("a", 8193), "c1", ""), http.StatusBadRequest, ""},
		{"a crew name that is not a DNS label", op, writeBody(crewScope("Not_A_Crew"), id, textXFact, "c1", ""),
			http.StatusBadRequest, ""},
		{"a scope nobody defined", op, writeBody(obj{kScope: "galaxy"}, id, textXFact, "c1", ""), http.StatusBadRequest, ""},
		{"a Moot scope that names a reference", op, writeBody(obj{kScope: scopeMoot, kRef: "x"}, id, textXFact, "c1", ""),
			http.StatusBadRequest, ""},
		{"more than 16 attributes", a.Token, tooMany, http.StatusBadRequest, ""},
	}
	for _, c := range cases {
		got, out := r.post(c.who, pathWrite, c.body)
		if got != c.want || (c.state != "" && out[kStatus] != c.state) {
			t.Errorf("%s: status %d %v, want %d %s", c.name, got, out, c.want, c.state)
		}
	}
	r.wantIDs(a.Token, scope, "a refused write stores nothing")
}

func checkRecall(t testing.TB, r *rig) {
	a := r.cfg.CrewA
	scope := crewScope(a.Crew)
	r.put(a.Token, scope, r.name("one"), "the resolver "+r.id+" caches answers", "c1")
	r.put(a.Token, scope, r.name("two"), "the ingress class "+r.id+" is nginx", "c1")
	r.put(a.Token, scope, r.name("three"), "the registry mirror "+r.id+" is slow", "c1")
	out := r.want(http.StatusOK, a.Token, pathRecall, recallBody(scope, "resolver", 5))
	hits := list(out, kHits)
	var first obj
	if len(hits) > 0 {
		first, _ = hits[0].(obj)
	}
	if first == nil || factOf(first)[kID] != r.name("one") || first["relevant"] != true {
		t.Errorf("the fact that shares a word with the question must come first and be relevant: %v", hits)
	}
	if got := list(r.want(http.StatusOK, a.Token, pathRecall, recallBody(scope, "resolver", 1)), kHits); len(got) != 1 {
		t.Errorf("k=1 returned %d hits", len(got))
	}
	for _, h := range list(r.want(http.StatusOK, a.Token, pathRecall, recallBody(scope, "zzqqxxnothing", 5)), kHits) {
		if m, _ := h.(obj); m["relevant"] == true {
			t.Errorf("a question that matches nothing marked %v relevant", m)
		}
	}
	r.wantBadVector(scope)
}

// wantBadVector holds a store that ranks by meaning to its pinned dimension.
func (r *rig) wantBadVector(scope obj) {
	dim, _ := r.capabilities()["vectorDim"].(float64)
	if dim == 0 {
		return
	}
	q := obj{kScope: scope, kQuery: obj{"vector": make([]float32, int(dim)+1), "k": 1}}
	r.want(http.StatusBadRequest, r.cfg.CrewA.Token, pathRecall, q)
}
