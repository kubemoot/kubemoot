package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const (
	memoryPath         = "/api/v1/discussions/pilot/memory"
	crewFact           = "crew:nodes.master"
	crewAndPersonFacts = crewFact + ",person:prefs.tone"
)

func putFact(t *testing.T, kv jetstream.KeyValue, key, value string) {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"value": value, "learnedBy": testAgent, "learnedAt": "2026-12-01T10:00:00Z"})
	if _, err := kv.Put(context.Background(), key, raw); err != nil {
		t.Fatal(err)
	}
}

func memoryBucketOf(t *testing.T, js jetstream.JetStream, bucket string) jetstream.KeyValue {
	t.Helper()
	kv, err := js.CreateKeyValue(context.Background(), jetstream.KeyValueConfig{Bucket: bucket})
	if err != nil {
		t.Fatal(err)
	}
	return kv
}

func readMemory(t *testing.T, url, token string) (int, crewMemoryList) {
	t.Helper()
	resp := do(t, http.MethodGet, url, token, "")
	var got crewMemoryList
	if resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
	}
	return resp.StatusCode, got
}

func factKeys(l crewMemoryList) string {
	out := make([]string, 0, len(l.Facts))
	for _, f := range l.Facts {
		out = append(out, f.Scope+":"+f.Topic+"."+f.Key)
	}
	return strings.Join(out, ",")
}

// A gateway that verifies no one keeps no facts about people: it shows the crew's facts, and not
// those of another crew, which live in a bucket of their own.
func TestMemoryRouteShowsTheCrewsFactsOnlyWhenNoOneIsVerified(t *testing.T) {
	nc, js := jetStreamServer(t)
	kv := memoryBucketOf(t, js, memoryBucket)
	putFact(t, kv, "ns.pilot.nodes.master", "cp-1")
	putFact(t, kv, "ns.pilot.u.somebody.prefs.tone", "terse")
	putFact(t, memoryBucketOf(t, js, crewscope.Scope{Crew: testOtherID}.MemoryBucket()), "ns.other.nodes.secret", "theirs")
	srv := gatewayServer(t, nc)

	code, got := readMemory(t, srv.URL+memoryPath, "")
	if code != http.StatusOK || factKeys(got) != crewFact || got.Facts[0].Value != "cp-1" ||
		got.Facts[0].LearnedBy != testAgent || got.Facts[0].Namespace != "ns" || got.Facts[0].Crew != pilotCrew {
		t.Fatalf("status %d facts %+v", code, got)
	}
}

func TestMemoryRouteGivesAVerifiedPersonTheCrewsFactsAndTheirOwnOnly(t *testing.T) {
	nc, js := jetStreamServer(t)
	kv := memoryBucketOf(t, js, memoryBucket)
	alice := (identity.Hasher{}).ID(identity.IssuerKubernetes, userAlice)
	bob := (identity.Hasher{}).ID(identity.IssuerKubernetes, userBob)
	putFact(t, kv, "ns.pilot.nodes.master", "cp-1")
	putFact(t, kv, "ns.pilot.u."+alice+".prefs.tone", "terse")
	putFact(t, kv, "ns.pilot.u."+bob+".prefs.tone", "chatty")
	srv := enforcingServer(t, nc, false)

	if code, got := readMemory(t, srv.URL+memoryPath, tokenAlice); code != http.StatusOK ||
		factKeys(got) != crewAndPersonFacts {
		t.Fatalf("alice: status %d facts %q", code, factKeys(got))
	}
	code, got := readMemory(t, srv.URL+memoryPath, tokenBob)
	if code != http.StatusOK || factKeys(got) != crewAndPersonFacts || got.Facts[1].Value != "chatty" {
		t.Fatalf("bob sees his own, never alice's: status %d facts %+v", code, got.Facts)
	}
	if strings.Contains(factKeys(got), alice) {
		t.Fatal("a person's id is never on the wire")
	}
}

func TestMemoryRouteNeedsAVerifiedCallerWhenTheGatewayVerifies(t *testing.T) {
	nc, js := jetStreamServer(t)
	putFact(t, memoryBucketOf(t, js, memoryBucket), "ns.pilot.nodes.master", "cp-1")
	srv := enforcingServer(t, nc, false)
	if code, _ := readMemory(t, srv.URL+memoryPath, ""); code != http.StatusUnauthorized {
		t.Errorf("no token: %d, want 401", code)
	}
	if code, _ := readMemory(t, srv.URL+memoryPath, "garbage"); code != http.StatusUnauthorized {
		t.Errorf("a token nobody issued: %d, want 401", code)
	}
	if code, _ := readMemory(t, srv.URL+memoryPath, tokenNoRole); code != http.StatusForbidden && code != http.StatusNotFound {
		t.Errorf("a caller who may not use the crew: %d, want 403", code)
	}
	if code, got := readMemory(t, srv.URL+memoryPath, tokenAdmin); code != http.StatusOK || factKeys(got) != crewFact {
		t.Errorf("the guard admits a caller who may use the crew: %d %+v", code, got)
	}
}

func TestMemoryRouteOfACrewWithoutABucketIsAnEmptyList(t *testing.T) {
	nc, _ := jetStreamServer(t)
	code, got := readMemory(t, gatewayServer(t, nc).URL+memoryPath, "")
	if code != http.StatusOK || got.Facts == nil || len(got.Facts) != 0 {
		t.Fatalf("status %d facts %#v", code, got.Facts)
	}
}

func TestMemoryRouteSkipsWhatItCannotReadAndSaysSo(t *testing.T) {
	nc, js := jetStreamServer(t)
	kv := memoryBucketOf(t, js, memoryBucket)
	putFact(t, kv, "ns.pilot.nodes.master", "cp-1")
	if _, err := kv.Put(context.Background(), "ns.pilot.nodes.broken", []byte("not json")); err != nil {
		t.Fatal(err)
	}
	putFact(t, kv, "ns.pilot.nodes.gone", "x")
	if err := kv.Delete(context.Background(), "ns.pilot.nodes.gone"); err != nil {
		t.Fatal(err)
	}
	code, got := readMemory(t, gatewayServer(t, nc).URL+memoryPath, "")
	if code != http.StatusOK || factKeys(got) != crewFact || got.Skipped != 2 {
		t.Fatalf("status %d facts %q skipped %d: an unreadable entry and a deleted key are reported, never hidden",
			code, factKeys(got), got.Skipped)
	}
}

func TestMemoryRouteRejectsABadCrew(t *testing.T) {
	nc, _ := jetStreamServer(t)
	if code, _ := readMemory(t, gatewayServer(t, nc).URL+"/api/v1/discussions/a.b/memory", ""); code != http.StatusBadRequest {
		t.Errorf("status %d, want 400", code)
	}
}
