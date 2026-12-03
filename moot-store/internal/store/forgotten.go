package store

// ReasonForgotten is the reason a write is rejected with when its fact was erased: the store keeps a
// forgotten record of it and never takes the fact back (Open Memory Protocol section 3.3.6,
// anti-resurrection). It is also the reason an import reports.
const ReasonForgotten = "forgotten"

// MaxForgottenIDs is the most ids one Forgotten request asks about: an import's object limit.
const MaxForgottenIDs = 5000

// ForgottenKey is the identity of a forgotten record: the keyed hash of the fact's scope and
// identifier, under the Moot's hash key. scopeKey is what names the scope inside the store: empty for the
// Moot, the crew name, the keyed hash of the person. A record holds this key and the time of the erasure
// and nothing of the fact: no text, no attributes, no source. Rotating the hash key makes every earlier
// record unmatchable, the forget-everyone lever working as it does for people.
func ForgottenKey(cfg Config, scope Scope, scopeKey, id string) string {
	// A zero byte cannot occur in a scope name or an identifier, so no two inputs share a key.
	return HashPrincipal(cfg.HashKey, "forgotten\x00"+string(scope)+"\x00"+scopeKey+"\x00"+id)
}

// RefuseForgotten is the receipt of a write whose fact was erased.
func RefuseForgotten() Receipt { return *refuse(ReasonForgotten) }
