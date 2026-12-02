package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	opscope "github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	// defaultConversationLimit and maxConversationLimit bound how many conversations
	// one list returns.
	defaultConversationLimit = 20
	maxConversationLimit     = 100
	// listReadTimeout bounds one read of the discussion stream for a list.
	listReadTimeout = 10 * time.Second
	// listFetchBatch is how many messages one fetch of a list reads.
	listFetchBatch = 500
)

// conversationAcc collects the turns of one conversation as thread_start messages
// arrive.
type conversationAcc struct {
	id         string
	question   string
	questionAt time.Time
	first      time.Time
	last       time.Time
	turns      int64
	threads    map[string]struct{}
	// crews are the crews whose discussions answered the conversation, in the order they first did.
	crews []string
}

// noteCrew records a crew that answered, once, in the order they first did.
func (c *conversationAcc) noteCrew(crew string) {
	if crew != "" && !slices.Contains(c.crews, crew) {
		c.crews = append(c.crews, crew)
	}
}

// add records one turn, a thread_start published at, with its question.
// The question kept is that of the earliest turn that has one.
// A thread seen again (its thread_start is published on more than one channel) is one turn.
func (c *conversationAcc) add(thread, question string, at time.Time, crew string) {
	c.noteCrew(crew)
	if thread != "" {
		if _, seen := c.threads[thread]; seen {
			return
		}
		c.threads[thread] = struct{}{}
	}
	c.turns++
	if question != "" && (c.question == "" || at.Before(c.questionAt)) {
		c.question, c.questionAt = question, at
	}
	if c.first.IsZero() || at.Before(c.first) {
		c.first = at
	}
	if at.After(c.last) {
		c.last = at
	}
}

// conversationIndex groups thread_start messages by conversation.
type conversationIndex map[string]*conversationAcc

// observe records m when it is a thread_start of a conversation.
func (idx conversationIndex) observe(m discussMsg) {
	if m.data.MessageType != msgThreadStart {
		return
	}
	id := conversationOf(m.data)
	if id == "" {
		return
	}
	acc, ok := idx[id]
	if !ok {
		acc = &conversationAcc{id: id, threads: map[string]struct{}{}}
		idx[id] = acc
	}
	acc.add(m.data.ThreadID, questionOf(m.data), m.published, m.crew)
}

// conversationOf is the conversation a thread_start belongs to: its conversationId, or,
// for a thread a person started without one (the dashboard does), the thread's own ID,
// so that thread is a one-turn conversation under that ID.
func conversationOf(data bus.DiscussionMessage) string {
	if id, _ := data.Metadata[metaConversationID].(string); id != "" {
		return id
	}
	return data.ThreadID
}

// questionOf is the user's question a thread_start carries: metadata.userQuery, else
// its content.
func questionOf(data bus.DiscussionMessage) string {
	if q := metaString(data, "userQuery"); q != "" {
		return q
	}
	return data.Content
}

// newestFirst lists the conversations by their latest turn, newest first, at most limit.
func (idx conversationIndex) newestFirst(limit int) []bus.ConversationSummary {
	return idx.newestFirstWhere(limit, nil)
}

// visibility decides whether a conversation is listed, and names its owner for the list.
// A nil visibility lists every conversation, with no owner.
type visibility func(conversationID string) (owner string, listed bool)

// newestFirstWhere is newestFirst over the conversations visible lists, so the limit counts
// only what the caller may see.
func (idx conversationIndex) newestFirstWhere(limit int, visible visibility) []bus.ConversationSummary {
	if limit < 0 {
		limit = 0
	}
	if limit > maxConversationLimit {
		limit = maxConversationLimit
	}
	accs := make([]*conversationAcc, 0, len(idx))
	for _, acc := range idx {
		accs = append(accs, acc)
	}
	sort.Slice(accs, func(i, j int) bool {
		if accs[i].last.Equal(accs[j].last) {
			return accs[i].id < accs[j].id
		}
		return accs[i].last.After(accs[j].last)
	})
	out := []bus.ConversationSummary{}
	for _, acc := range accs {
		if len(out) == limit {
			break
		}
		owner := ""
		if visible != nil {
			var listed bool
			if owner, listed = visible(acc.id); !listed {
				continue
			}
		}
		out = append(out, bus.ConversationSummary{
			ConversationID: acc.id, Question: acc.question, Turns: acc.turns, Owner: owner, Crews: acc.crews,
			StartedAt:  acc.first.UTC().Format(time.RFC3339),
			LastTurnAt: acc.last.UTC().Format(time.RFC3339),
		})
	}
	return out
}

// listConversations reads the crew's thread_start messages the discussion stream still
// holds and returns its most recent conversations. A coordinator's thread_start is on the
// broadcast channel and a person's on the thread's own channel, so every channel is read.
// The message type is not in the subject, so the crew's whole stream is read and the thread_starts
// kept. The read is bounded by the discussion stream itself (at most 5,000 messages across all crews
// and one day; 343 messages, 655 KiB, on the homelab stream when measured), which is at most ten
// fetches of listFetchBatch within listReadTimeout.
func listConversations(
	ctx context.Context, js jetstream.JetStream, scope crewscope.Scope, limit int, visible visibility,
) ([]bus.ConversationSummary, error) {
	idx := conversationIndex{}
	if err := readSubject(ctx, js, scope, scope.DiscussFilter(), idx.observe); err != nil {
		return nil, err
	}
	return idx.newestFirstWhere(limit, visible), nil
}

// readSubject passes observe every message the discussion stream holds on filter, as they
// were when the read began, within listReadTimeout.
func readSubject(
	ctx context.Context, js jetstream.JetStream, scope crewscope.Scope, filter string, observe func(discussMsg),
) error {
	return readStreamSubject(ctx, js, scope.DiscussStream(), filter, func(msg jetstream.Msg) {
		if m, ok := toDiscussMsg(msg); ok {
			if d, err := opscope.ParseDiscussSubject(msg.Subject()); err == nil {
				m.crew = d.Crew
			}
			observe(m)
		}
	})
}

// readStreamSubject passes observe every message stream holds on filter, as they were when the read
// began, within listReadTimeout.
func readStreamSubject(
	ctx context.Context, js jetstream.JetStream, stream, filter string, observe func(jetstream.Msg),
) error {
	ctx, cancel := context.WithTimeout(ctx, listReadTimeout)
	defer cancel()
	consumer, err := js.CreateConsumer(ctx, stream, jetstream.ConsumerConfig{
		AckPolicy:         jetstream.AckNonePolicy,
		DeliverPolicy:     jetstream.DeliverAllPolicy,
		FilterSubject:     filter,
		InactiveThreshold: inactiveThreshold,
	})
	if err != nil {
		return err
	}
	defer deleteConsumer(ctx, js, stream, consumer.CachedInfo().Name)
	return readPending(ctx, consumer, int(consumer.CachedInfo().NumPending), func(msg jetstream.Msg) {
		if fromOwnStream(msg, stream) {
			observe(msg)
		}
	})
}

// deleteConsumer removes a list's consumer, even when the request's context is done,
// within a short bound. Its inactive threshold removes it otherwise.
func deleteConsumer(ctx context.Context, js jetstream.JetStream, stream, name string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = js.DeleteConsumer(ctx, stream, name)
}

// readPending reads the pending messages of consumer, which were there when it was
// created, and passes each to observe. It stops with ctx's error when ctx is done.
func readPending(ctx context.Context, consumer jetstream.Consumer, pending int, observe func(jetstream.Msg)) error {
	for pending > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch, err := consumer.Fetch(min(pending, listFetchBatch), jetstream.FetchMaxWait(2*time.Second))
		if err != nil {
			return err
		}
		read := 0
		for msg := range batch.Messages() {
			read++
			observe(msg)
		}
		if err := batch.Error(); err != nil && !errors.Is(err, jetstream.ErrNoMessages) {
			return err
		}
		if read == 0 {
			return nil
		}
		pending -= read
	}
	return nil
}

// parseLimit reads the limit query parameter: the default when absent, capped at
// maxConversationLimit.
func parseLimit(raw string) (int, error) {
	if raw == "" {
		return defaultConversationLimit, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, errors.New("limit must be a positive whole number")
	}
	return min(n, maxConversationLimit), nil
}

// listConversationsHandler answers GET /api/v1/discussions/{crew} with the crew's
// recent conversations, newest first.
func (h *Handler) listConversationsHandler(w http.ResponseWriter, r *http.Request) {
	scope, ok := h.scopeFor(w, r.PathValue("crew"))
	if !ok {
		return
	}
	limit, err := parseLimit(r.URL.Query().Get("limit"))
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	visible, failed, ok := h.listVisibility(w, r, scope)
	if !ok {
		return
	}
	js, ok := h.jetStreamFor(w)
	if !ok {
		return
	}
	conversations, err := listConversations(r.Context(), js, scope, limit, visible)
	if checkErr := failed(); err == nil && checkErr != nil {
		h.failedCheck(w, scope, checkErr)
		return
	}
	if err != nil {
		handlerLog.Error(err, "Failed to list conversations", "crew", scope.Crew)
		httpError(w, http.StatusServiceUnavailable, "could not read the discussion stream")
		return
	}
	writeJSON(w, http.StatusOK, bus.ConversationList{Conversations: conversations})
}

// listNamespaceConversations is listConversations over every crew of the namespace: a person's
// conversations with the whole Moot.
func listNamespaceConversations(
	ctx context.Context, js jetstream.JetStream, namespace string, crews []string, limit int, visible visibility,
) ([]bus.ConversationSummary, error) {
	idx := conversationIndex{}
	for _, crew := range crews {
		scope := crewscope.Scope{Namespace: namespace, Crew: crew}
		// Each crew's discussion is a stream of its own; a crew whose stream is gone has none to list.
		err := readSubject(ctx, js, scope, scope.DiscussFilter(), idx.observe)
		if err != nil && !errors.Is(err, jetstream.ErrStreamNotFound) {
			return nil, err
		}
	}
	return idx.newestFirstWhere(limit, visible), nil
}

// listMootConversationsHandler answers GET /api/v1/conversations with the caller's recent
// conversations with every crew of the namespace, newest first. A conversation belongs to the
// Moot and its owner, so it lists once however many crews answered it, with the crews that did.
// It never lists another caller's conversation.
func (h *Handler) listMootConversationsHandler(w http.ResponseWriter, r *http.Request) {
	limit, err := parseLimit(r.URL.Query().Get("limit"))
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	scope := crewscope.Scope{Namespace: h.namespace}
	var visible visibility
	failed := func() error { return nil }
	if h.enforcing() {
		store, ok := h.ownerStore(w, scope)
		if !ok {
			return
		}
		visible, failed = ownVisibility(r, store, scope)
	}
	js, ok := h.jetStreamFor(w)
	if !ok {
		return
	}
	crews, err := h.crewNames(r.Context(), scope)
	if err != nil {
		h.failedCheck(w, scope, err)
		return
	}
	conversations, err := listNamespaceConversations(r.Context(), js, h.namespace, crews, limit, visible)
	if checkErr := failed(); err == nil && checkErr != nil {
		h.failedCheck(w, scope, checkErr)
		return
	}
	if err != nil {
		handlerLog.Error(err, "Failed to list the namespace's conversations")
		httpError(w, http.StatusServiceUnavailable, "could not read the discussion stream")
		return
	}
	writeJSON(w, http.StatusOK, bus.ConversationList{Conversations: conversations})
}

// jetStreamFor returns the JetStream context, or writes a 503 and returns false when
// NATS is not configured or not connected.
func (h *Handler) jetStreamFor(w http.ResponseWriter) (jetstream.JetStream, bool) {
	if !h.natsClient.IsConfigured() {
		httpError(w, http.StatusServiceUnavailable, errNATSNotConfigured)
		return nil, false
	}
	js, err := h.natsClient.JetStream()
	if err != nil {
		handlerLog.Error(err, "Failed to get JetStream")
		httpError(w, http.StatusServiceUnavailable, "NATS connection failed")
		return nil, false
	}
	return js, true
}
