package api

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/nats-io/nats.go/jetstream"
)

// The door keeps the standing of the person a conversation belongs to in the Moot's owner bucket, so a restarted
// door still knows whom a peer call is made for. It writes that bucket directly, as it does for the owner and
// lineage records: the Moot store's contract has no operation for either, and the bucket is the door's alone to
// write. A record is written when the door admits the person's question, one for each crew asked, and ends when the
// crew's threads of the conversation have closed: it is deleted from the close message, never by a timer. It holds the
// principal hash the owner record holds and the expiry of the token the person asked with, and nothing else about the
// person: no identity attributes, no credential, no question.

// standingKeyPrefix starts the key of every standing record: standing.<namespace>.<conversation>.<crew>.
const standingKeyPrefix = "standing."

// standingRecord is a crew's standing of a conversation as the owner bucket keeps it. Conversation and Crew name the
// record, and Crew is the crew whose threads end it; Incognito is the conversation's flag, which the callee inherits.
// The person is PrincipalID and ExpiresAt alone.
type standingRecord struct {
	Conversation string `json:"conversation"`
	Crew         string `json:"crew"`
	// PrincipalID is the owner record's hash of the person; a record that names another person than the
	// owner record is ignored and removed.
	PrincipalID string `json:"principalId"`
	Incognito   bool   `json:"incognito,omitempty"`
	// ExpiresAt is when the token the person asked with expires, RFC 3339, or empty when it names none. A restarted
	// door trusts the record until then and no longer.
	ExpiresAt string `json:"expiresAt,omitempty"`
}

// standingStore keeps the records. The door's one implementation is the owner bucket.
type standingStore interface {
	Put(ctx context.Context, rec standingRecord) error
	Get(ctx context.Context, conversation, crew string) (standingRecord, bool, error)
	// Of are the records of one conversation, one for each crew asked.
	Of(ctx context.Context, conversation string) ([]standingRecord, error)
	Delete(ctx context.Context, conversation, crew string) error
	// DeleteOf removes every record of the conversation.
	DeleteOf(ctx context.Context, conversation string) error
	All(ctx context.Context) ([]standingRecord, error)
}

// StandingSource opens the store of standing records.
type StandingSource func(ctx context.Context) (standingStore, error)

// recordOf is the record of an asker: the hash and the expiry, never the identity.
func recordOf(conversation string, a asker) standingRecord {
	rec := standingRecord{Conversation: conversation, Crew: a.crew, PrincipalID: a.principalID, Incognito: a.incognito}
	if !a.expires.IsZero() {
		rec.ExpiresAt = a.expires.UTC().Format(time.RFC3339)
	}
	return rec
}

// asker is the asker a record describes. It holds no identity, so it is resumed: the door has what it stored
// and nothing to check the person's access with.
func (rec standingRecord) asker() asker {
	a := asker{incognito: rec.Incognito, crew: rec.Crew, principalID: rec.PrincipalID, resumed: true}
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

func (s kvStanding) key(conversation, crew string) string {
	return s.prefix() + conversation + "." + crew
}

// Put implements standingStore.
func (s kvStanding) Put(ctx context.Context, rec standingRecord) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	_, err = s.kv.Put(ctx, s.key(rec.Conversation, rec.Crew), data)
	return err
}

// Get implements standingStore. A record that cannot be read is a record that is not there, and is removed.
func (s kvStanding) Get(ctx context.Context, conversation, crew string) (standingRecord, bool, error) {
	entry, err := s.kv.Get(ctx, s.key(conversation, crew))
	if errors.Is(err, jetstream.ErrKeyNotFound) {
		return standingRecord{}, false, nil
	}
	if err != nil {
		return standingRecord{}, false, err
	}
	var rec standingRecord
	if json.Unmarshal(entry.Value(), &rec) != nil || rec.Conversation != conversation || rec.Crew != crew {
		handlerLog.Info("A standing record could not be read and is removed", "severity", "warning", "crew", crew)
		removeRecord(ctx, s, conversation, crew)
		return standingRecord{}, false, nil
	}
	return rec, true, nil
}

// Delete implements standingStore; a record that is not there is already deleted.
func (s kvStanding) Delete(ctx context.Context, conversation, crew string) error {
	err := s.kv.Delete(ctx, s.key(conversation, crew))
	if errors.Is(err, jetstream.ErrKeyNotFound) {
		return nil
	}
	return err
}

// Of implements standingStore. A conversation id holds no dot, so the filter names this conversation alone.
func (s kvStanding) Of(ctx context.Context, conversation string) ([]standingRecord, error) {
	return s.read(ctx, s.prefix()+conversation+".*")
}

// DeleteOf implements standingStore.
func (s kvStanding) DeleteOf(ctx context.Context, conversation string) error {
	recs, err := s.Of(ctx, conversation)
	for _, rec := range recs {
		err = errors.Join(err, s.Delete(ctx, rec.Conversation, rec.Crew))
	}
	return err
}

// All implements standingStore.
func (s kvStanding) All(ctx context.Context) ([]standingRecord, error) {
	return s.read(ctx, s.prefix()+">")
}

// read lists the records whose keys match the filter.
func (s kvStanding) read(ctx context.Context, filter string) ([]standingRecord, error) {
	keys, err := s.kv.ListKeysFiltered(ctx, filter)
	if err != nil {
		return nil, err
	}
	var names []string
	for key := range keys.Keys() {
		names = append(names, key)
	}
	var out []standingRecord
	for _, key := range names {
		entry, err := s.kv.Get(ctx, key)
		if errors.Is(err, jetstream.ErrKeyNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var rec standingRecord
		if json.Unmarshal(entry.Value(), &rec) == nil && s.key(rec.Conversation, rec.Crew) == key {
			out = append(out, rec)
		}
	}
	return out, nil
}

// standings is the door's store of standing records: the one given at construction, else the owner bucket.
func (h *Handler) standings(ctx context.Context) (standingStore, error) {
	if h.peers != nil && h.peers.settings.Standing != nil {
		return h.peers.settings.Standing(ctx)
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
