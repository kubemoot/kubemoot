package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
)

// eraser removes one conversation from every store that holds it.
type eraser struct {
	js    jetstream.JetStream
	scope crewscope.Scope
	id    string
	// crews are the crews of the namespace whose history decides whether the owner record goes.
	crews  []string
	report erasure
	// store is the Moot store, which holds the memory facts; nil when the install runs none.
	store MemoryStore
}

// withStore names the Moot store whose facts the conversation produced.
func (e *eraser) withStore(s MemoryStore) *eraser {
	e.store = s
	return e
}

// withCrews names the crews of the namespace, whose history keeps the owner record.
func (e *eraser) withCrews(crews []string) *eraser {
	e.crews = crews
	return e
}

func newEraser(js jetstream.JetStream, scope crewscope.Scope, id string) *eraser {
	e := &eraser{js: js, scope: scope, id: id}
	e.report.ConversationID = id
	e.report.Kept = kept
	return e
}

// erase removes the conversation, whose threads in the discussion stream are known, from each
// store, and reports what it removed. A store that cannot be cleared is reported in Failed and
// the rest are still cleared; the delete is repeatable. The history and the owner record go
// last: they name the threads and the owner, so a delete that stopped early can be repeated.
func (e *eraser) erase(ctx context.Context, streamThreads []string) erasure {
	history, historyThreads, err := e.readHistory(ctx)
	e.fail("history", err)
	threads := validThreads(append(append([]string{}, streamThreads...), historyThreads...))
	e.report.Threads = threads

	e.discussion(ctx, threads)
	e.coordinatorLog(ctx, threads)
	e.workspace(ctx, threads)
	e.scheduled(ctx, threads)
	e.memory(ctx, threads)
	// The history and the owner record name what is left to clear, so they stay until every
	// other store is clear: a delete that failed can be repeated by the owner.
	if len(e.report.Failed) > 0 {
		return e.report
	}
	if history {
		e.purge(ctx, e.scope.ConversationsBucket(), bus.ConversationHistoryKey(e.scope.Namespace, e.scope.Crew, e.id),
			"history", &e.report.Deleted.History)
	}
	if len(e.report.Failed) == 0 {
		// The owner record belongs to the namespace: another crew that still holds the conversation's
		// history keeps it, so its owner stays its owner there.
		if !e.otherCrewsHoldHistory(ctx) {
			ownerKey := bus.ConversationOwnerKey(e.scope.Namespace, e.id)
			e.purgeIfPresent(ctx, e.scope.OwnersBucket(), ownerKey, "owner", &e.report.Deleted.Owner)
			var standing int64
			e.purgeIfPresent(ctx, e.scope.OwnersBucket(),
				kvStanding{namespace: e.scope.Namespace}.key(e.id), "standing", &standing)
		}
		var notes int64
		e.purgeIfPresent(ctx, e.scope.ConversationsBucket(), bus.ConversationNeedsKey(e.scope.Namespace, e.scope.Crew, e.id),
			"needs", &notes)
	}
	return e.report
}

// otherCrewsHoldHistory reports whether any crew of the namespace still holds the conversation's
// history. A failed read says it does, and records the owner store as not cleared, so the delete
// is repeated and the record is never freed while history may remain.
func (e *eraser) otherCrewsHoldHistory(ctx context.Context) bool {
	held, err := ownerStore{js: e.js, crews: e.crews}.historyExists(ctx, e.scope, e.id)
	if err != nil {
		e.fail("owner", err)
		return true
	}
	return held
}

// fail records a store that could not be cleared.
func (e *eraser) fail(store string, err error) {
	if err != nil {
		handlerLog.Error(err, "Could not clear a store of a deleted conversation", "crew", e.scope.Crew, "store", store)
		e.report.Failed = append(e.report.Failed, store)
	}
}

// bucket opens a KV bucket, and is nil when the bucket does not exist.
func (e *eraser) bucket(ctx context.Context, name string) (jetstream.KeyValue, error) {
	kv, err := e.js.KeyValue(ctx, name)
	if errors.Is(err, jetstream.ErrBucketNotFound) {
		return nil, nil
	}
	return kv, err
}

// readHistory reports whether the conversation has a history and the threads of its turns.
func (e *eraser) readHistory(ctx context.Context) (held bool, threads []string, err error) {
	kv, err := e.bucket(ctx, e.scope.ConversationsBucket())
	if kv == nil || err != nil {
		return false, nil, err
	}
	entry, err := kv.Get(ctx, bus.ConversationHistoryKey(e.scope.Namespace, e.scope.Crew, e.id))
	if errors.Is(err, jetstream.ErrKeyNotFound) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	var history bus.ConversationHistory
	if json.Unmarshal(entry.Value(), &history) == nil {
		for _, t := range history.Turns {
			threads = append(threads, t.ThreadID)
		}
	}
	return true, threads, nil
}

// purge removes every revision of a key in the conversations bucket, counting one.
func (e *eraser) purge(ctx context.Context, bucket, key, store string, count *int64) {
	kv, err := e.bucket(ctx, bucket)
	if kv == nil || err != nil {
		e.fail(store, err)
		return
	}
	if err := kv.Purge(ctx, key); err != nil {
		e.fail(store, err)
		return
	}
	*count++
}

// purgeIfPresent is purge for a key that may not exist.
func (e *eraser) purgeIfPresent(ctx context.Context, bucket, key, store string, count *int64) {
	kv, err := e.bucket(ctx, bucket)
	if kv == nil || err != nil {
		e.fail(store, err)
		return
	}
	if _, err := kv.Get(ctx, key); errors.Is(err, jetstream.ErrKeyNotFound) {
		return
	} else if err != nil {
		e.fail(store, err)
		return
	}
	e.purge(ctx, bucket, key, store, count)
}

// purgeSubjects removes from a stream every message on the subjects, and counts them. A stream
// that does not exist holds none.
func (e *eraser) purgeSubjects(ctx context.Context, stream string, subjects []string) (int64, error) {
	s, err := e.js.Stream(ctx, stream)
	if errors.Is(err, jetstream.ErrStreamNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var removed int64
	for _, subject := range subjects {
		info, err := s.Info(ctx, jetstream.WithSubjectFilter(subject))
		if err != nil {
			return removed, err
		}
		var n int64
		for _, count := range info.State.Subjects {
			n += int64(count)
		}
		if n == 0 {
			continue
		}
		if err := s.Purge(ctx, jetstream.WithPurgeSubject(subject)); err != nil {
			return removed, err
		}
		removed += n
	}
	return removed, nil
}

// discussion removes the threads' messages from the discussion stream.
func (e *eraser) discussion(ctx context.Context, threads []string) {
	subjects := make([]string, 0, len(threads))
	for _, t := range threads {
		subjects = append(subjects, e.scope.DiscussSubject("*", t))
	}
	n, err := e.purgeSubjects(ctx, e.scope.DiscussStream(), subjects)
	e.report.Deleted.DiscussionMessages += n
	e.fail("discussion stream", err)
}

// coordinatorLog removes the threads' coordinator decision logs.
func (e *eraser) coordinatorLog(ctx context.Context, threads []string) {
	subjects := make([]string, 0, len(threads))
	for _, t := range threads {
		subjects = append(subjects, e.scope.CoordinatorSubject(t))
	}
	n, err := e.purgeSubjects(ctx, e.scope.CoordinatorStream(), subjects)
	e.report.Deleted.CoordinatorEvents += n
	e.fail("coordinator log", err)
}

// workspace removes the threads' objects, <namespace>/<crew>/<thread>/<agent>/<object>, from
// the crew's workspace.
func (e *eraser) workspace(ctx context.Context, threads []string) {
	prefixes := make([]string, 0, len(threads))
	for _, t := range threads {
		prefixes = append(prefixes, e.scope.Namespace+"/"+e.scope.Crew+"/"+t+"/")
	}
	n, err := e.clearObjects(ctx, e.scope.WorkspaceBucket(), prefixes)
	e.report.Deleted.WorkspaceObjects += n
	e.fail("workspace", err)
}

// clearObjects deletes the objects of a bucket whose names start with a prefix.
func (e *eraser) clearObjects(ctx context.Context, bucket string, prefixes []string) (int64, error) {
	store, err := e.js.ObjectStore(ctx, bucket)
	if errors.Is(err, jetstream.ErrBucketNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	infos, err := store.List(ctx)
	if err != nil && !errors.Is(err, jetstream.ErrNoObjectsFound) {
		return 0, err
	}
	var removed int64
	for _, info := range infos {
		if info.Deleted || !hasAnyPrefix(info.Name, prefixes) {
			continue
		}
		if err := store.Delete(ctx, info.Name); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

func hasAnyPrefix(name string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// scheduled removes the reminders and follow-ups scheduled from the threads, which would
// otherwise fire into a conversation that no longer exists.
func (e *eraser) scheduled(ctx context.Context, threads []string) {
	n, err := e.purgeMatching(ctx, e.scope.ScheduledBucket(), ">", func(value []byte) bool {
		var rec bus.ScheduledRecord
		return json.Unmarshal(value, &rec) == nil && rec.Namespace == e.scope.Namespace &&
			rec.Crew == e.scope.Crew && contains(threads, rec.SourceThreadID)
	})
	e.report.Deleted.Scheduled += n
	e.fail("scheduled", err)
}

// memory removes the facts the conversation produced, wherever the Moot store keeps them: a fact
// names the conversation it came from, which for the agent runtime is the discussion thread id (or
// the conversation id when the turn had no thread). The store removes a fact only this conversation
// produced and only drops the link from one others share. An install with no store keeps no facts.
func (e *eraser) memory(ctx context.Context, threads []string) {
	if e.store == nil {
		return
	}
	ids := append([]string{}, threads...)
	if e.id != "" && !contains(ids, e.id) {
		ids = append(ids, e.id)
	}
	for _, id := range ids {
		erased, err := e.store.EraseConversation(ctx, id)
		e.report.Deleted.MemoryFacts += int64(erased.Facts)
		if err != nil {
			e.fail("crew memory", err)
			return
		}
	}
}

func contains(values []string, v string) bool {
	if v == "" {
		return false
	}
	for _, have := range values {
		if have == v {
			return true
		}
	}
	return false
}

// purgeMatching purges the keys of a bucket matching filter whose value matches, and counts them.
func (e *eraser) purgeMatching(
	ctx context.Context, bucket, filter string, matches func(value []byte) bool,
) (int64, error) {
	kv, err := e.bucket(ctx, bucket)
	if kv == nil || err != nil {
		return 0, err
	}
	lister, err := kv.ListKeysFiltered(ctx, filter)
	if err != nil {
		return 0, err
	}
	var removed int64
	for key := range lister.Keys() {
		entry, err := kv.Get(ctx, key)
		if errors.Is(err, jetstream.ErrKeyNotFound) {
			continue
		}
		if err != nil {
			return removed, err
		}
		if !matches(entry.Value()) {
			continue
		}
		if err := kv.Purge(ctx, key); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}
