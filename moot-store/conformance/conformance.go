// Package conformance holds a memory store to the Moot store API: the same checks over HTTP against any
// store URL. Kubemoot runs it in CI against its own store on each backend; a third party runs it against
// a replacement or an adopted memory service, and passing it is what proves that service works with
// Kubemoot. The checks speak only the wire contract (docs/reference/moot-store-api.md): the package
// imports nothing of the store's internals.
package conformance

import (
	"net/http"
	"strings"
	"testing"
)

// Caller is a registered workload: the token it presents and, for an agent runtime, its crew.
type Caller struct {
	Token string
	Crew  string
}

// Config says which store to hold to the contract and which callers it has registered. The store must
// know four callers: an agent runtime for each of two crews, the gateway and the operator.
type Config struct {
	// URL is the store's base URL, without a trailing slash.
	URL string
	// CrewA and CrewB are two agent runtimes of two different crews.
	CrewA, CrewB Caller
	// Gateway and Operator are the tokens of the Moot-wide components.
	Gateway, Operator string
	// Assertion returns the door's signed person assertion for a principal. Nil means the store's door key
	// is not available to the suite, and the checks that need an assertion are skipped.
	Assertion func(principal string) (string, error)
	// Client sends the requests; nil means a client with no redirects followed.
	Client *http.Client
}

// The names of the conformance checks, in the order they run.
const (
	CheckProbes            = "probes answer without a token and capabilities needs one"
	CheckAuthorization     = "each component reaches only its own operations"
	CheckCrewConfinement   = "a runtime is confined to its crew and the Moot's memory grows by promotion"
	CheckWriteStatuses     = "a write is accepted, merged or replaced"
	CheckWriteModes        = "add and edit modes check and write in one step"
	CheckDataRule          = "the data rule refuses what the store may not keep"
	CheckRecall            = "recall puts relevant facts first and honours k"
	CheckPersonAssertion   = "a person scope opens only for the door's assertion for that person"
	CheckPersonDoor        = "a person's export and erasure are the gateway's alone"
	CheckExport            = "export names one scope and carries no sources and no vectors"
	CheckEraseConversation = "erasure by conversation keeps a fact another conversation produced"
	CheckErasePrincipal    = "erasure by person keeps a fact another person produced"
	CheckEraseScope        = "erasure by scope removes that scope and no other"
	CheckErasureIsFinal    = "an erased fact cannot be written again and the record holds nothing of it"
	CheckConversations     = "a conversation belongs to its owner"
	CheckAudit             = "audit is content-free and append-only"
	CheckFitness           = "fitness scores are idempotent per run and scenario"
	CheckTrialScope        = "a trial scope is its crew's own and apart from the crew's memory"
	CheckRequestRules      = "bad requests are refused with a fixed error that echoes nothing"
)

type check struct {
	name string
	run  func(t testing.TB, r *rig)
}

// checks is the conformance table: every store passes every row.
var checks = []check{
	{CheckProbes, checkProbes},
	{CheckAuthorization, checkAuthorization},
	{CheckCrewConfinement, checkCrewConfinement},
	{CheckWriteStatuses, checkWriteStatuses},
	{CheckWriteModes, checkWriteModes},
	{CheckDataRule, checkDataRule},
	{CheckRecall, checkRecall},
	{CheckPersonAssertion, checkPersonAssertion},
	{CheckPersonDoor, checkPersonDoor},
	{CheckExport, checkExport},
	{CheckEraseConversation, checkEraseConversation},
	{CheckErasePrincipal, checkErasePrincipal},
	{CheckEraseScope, checkEraseScope},
	{CheckErasureIsFinal, checkErasureIsFinal},
	{CheckConversations, checkConversations},
	{CheckAudit, checkAudit},
	{CheckFitness, checkFitness},
	{CheckTrialScope, checkTrialScope},
	{CheckRequestRules, checkRequestRules},
}

// Names lists the checks in the order Run runs them.
func Names() []string {
	out := make([]string, len(checks))
	for i, c := range checks {
		out[i] = c.name
	}
	return out
}

// Run holds the store at cfg.URL to the Moot store API. Each check is a sub-test, so a failure names the
// clause it breaks. The checks run one after another against the one store: they share its Moot scope and
// name everything they write with an id of their own, so a store that holds data from earlier runs is fine.
func Run(t *testing.T, cfg Config) {
	t.Helper()
	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) { c.run(t, newRig(t, cfg)) })
	}
}

// failureText joins what a recorded check reported.
func failureText(failures []string) string { return strings.Join(failures, "\n") }
