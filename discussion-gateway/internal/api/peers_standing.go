package api

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	"github.com/nats-io/nats.go/jetstream"
)

// The door keeps the standing of the person a conversation belongs to in the Moot's owner bucket, the bucket its
// owner and lineage records are in, so a restarted door still knows whom a peer call is made for. A record is
// written when the door admits the person's question, and ends when the conversation's threads have closed:
// it is deleted from the close message, never by a timer. It holds the principal hash the owner record holds and the
// attributes the access checks read, never the credential and never a question.

// standingKeyPrefix starts the key of every standing record: standing.<namespace>.<conversation>.
const standingKeyPrefix = "standing."

// standingRecord is a conversation's standing as the owner bucket keeps it.
type standingRecord struct {
	Conversation string `json:"conversation"`
	// Crew is the crew the person asked, whose threads decide when the record ends.
	Crew string `json:"crew"`
	// PrincipalID is the owner record's hash of the person; a record that names another person than the
	// owner record is ignored and removed.
	PrincipalID string              `json:"principalId"`
	Incognito   bool                `json:"incognito,omitempty"`
	Issuer      string              `json:"issuer,omitempty"`
	Subject     string              `json:"subject,omitempty"`
	UID         string              `json:"uid,omitempty"`
	Groups      []string            `json:"groups,omitempty"`
	Extra       map[string][]string `json:"extra,omitempty"`
	// ExpiresAt is when the token the person asked with expires, RFC 3339, or empty when it names none. From then on
	// the door checks the person's access again before each call.
	ExpiresAt string `json:"expiresAt,omitempty"`
}

// standingStore keeps the records. The door's one implementation is the owner bucket.
type standingStore interface {
	Put(ctx context.Context, rec standingRecord) error
	Get(ctx context.Context, conversation string) (standingRecord, bool, error)
	Delete(ctx context.Context, conversation string) error
	All(ctx context.Context) ([]standingRecord, error)
}

// recordOf is the record of an asker.
func recordOf(conversation string, a asker) standingRecord {
	rec := standingRecord{
		Conversation: conversation, Crew: a.crew, PrincipalID: a.principalID, Incognito: a.incognito,
		Issuer: a.id.Issuer, Subject: a.id.Subject, UID: a.id.UID, Groups: a.id.Groups, Extra: a.id.Extra,
	}
	if !a.expires.IsZero() {
		rec.ExpiresAt = a.expires.UTC().Format(time.RFC3339)
	}
	return rec
}

// askerOf is the asker a record describes.
func (rec standingRecord) asker() asker {
	a := asker{
		id: identity.Identity{
			Issuer: rec.Issuer, Subject: rec.Subject, UID: rec.UID, Groups: rec.Groups, Extra: rec.Extra,
		},
		incognito: rec.Incognito, crew: rec.Crew, principalID: rec.PrincipalID,
	}
	if end, err := time.Parse(time.RFC3339, rec.ExpiresAt); err == nil {
		a.expires = end
	}
	return a
}

// kvStanding is the standingStore over the namespace's owner bucket.
type kvStanding struct {
	kv        jetstream.KeyValue
	namespace string
}

func (s kvStanding) prefix() string { return standingKeyPrefix + s.namespace + "." }

func (s kvStanding) key(conversation string) string { return s.prefix() + conversation }

// Put implements standingStore.
func (s kvStanding) Put(ctx context.Context, rec standingRecord) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	_, err = s.kv.Put(ctx, s.key(rec.Conversation), data)
	return err
}

// Get implements standingStore. A record that cannot be read is a record that is not there, and is removed.
func (s kvStanding) Get(ctx context.Context, conversation string) (standingRecord, bool, error) {
	entry, err := s.kv.Get(ctx, s.key(conversation))
	if errors.Is(err, jetstream.ErrKeyNotFound) {
		return standingRecord{}, false, nil
	}
	if err != nil {
		return standingRecord{}, false, err
	}
	var rec standingRecord
	if json.Unmarshal(entry.Value(), &rec) != nil || rec.Conversation != conversation {
		return standingRecord{}, false, s.Delete(ctx, conversation)
	}
	return rec, true, nil
}

// Delete implements standingStore; a record that is not there is already deleted.
func (s kvStanding) Delete(ctx context.Context, conversation string) error {
	err := s.kv.Delete(ctx, s.key(conversation))
	if errors.Is(err, jetstream.ErrKeyNotFound) {
		return nil
	}
	return err
}

// All implements standingStore.
func (s kvStanding) All(ctx context.Context) ([]standingRecord, error) {
	keys, err := s.kv.ListKeysFiltered(ctx, s.prefix()+">")
	if err != nil {
		return nil, err
	}
	var names []string
	for key := range keys.Keys() {
		names = append(names, key)
	}
	var out []standingRecord
	for _, key := range names {
		conversation := key[len(s.prefix()):]
		rec, found, err := s.Get(ctx, conversation)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, rec)
		}
	}
	return out, nil
}

// standings is the door's store of standing records: the one a test gave, else the owner bucket.
func (h *Handler) standings(ctx context.Context) (standingStore, error) {
	if h.peers != nil && h.peers.standing != nil {
		return h.peers.standing, nil
	}
	js, err := h.natsClient.JetStream()
	if err != nil {
		return nil, err
	}
	kv, err := js.KeyValue(ctx, bus.ConversationOwnersBucket)
	if err != nil {
		return nil, err
	}
	return kvStanding{kv: kv, namespace: h.namespace}, nil
}
