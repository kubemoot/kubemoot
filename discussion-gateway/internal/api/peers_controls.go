package api

import (
	"context"
	"slices"

	"github.com/kubemoot/kubemoot/operator/pkg/lineage"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
)

// A call between crews puts a thread of another crew into the conversation. Stop, pause, resume and erase
// act on every thread of the conversation, so each reaches the crews the door's lineage records name, and
// stopping a caller's thread stops the threads it called.

// peerScopes are the other crews that hold threads of the conversation, from the lineage records: the
// callers and the callees of every call, sorted. Nothing is read from the request.
func (h *Handler) peerScopes(
	ctx context.Context, js jetstream.JetStream, scope crewscope.Scope, id string,
) ([]crewscope.Scope, error) {
	if h.peers == nil {
		return nil, nil
	}
	store, err := h.lineageStore(ctx, js)
	if err != nil {
		return nil, err
	}
	records, err := store.Of(ctx, id)
	if err != nil {
		return nil, err
	}
	return scopesOf(records, scope), nil
}

// scopesOf are the crews of the records other than the one the control came through.
func scopesOf(records []lineage.Record, through crewscope.Scope) []crewscope.Scope {
	var crews []string
	for _, r := range records {
		for _, crew := range []string{r.CallerCrew, r.CalleeCrew} {
			if crew != through.Crew && !slices.Contains(crews, crew) {
				crews = append(crews, crew)
			}
		}
	}
	slices.Sort(crews)
	out := make([]crewscope.Scope, 0, len(crews))
	for _, crew := range crews {
		if s, err := crewscope.New(through.Namespace, crew); err == nil {
			out = append(out, s)
		}
	}
	return out
}

// peerOpenThreads are the open threads of the conversation in the other crews the lineage names.
func (h *Handler) peerOpenThreads(
	ctx context.Context, js jetstream.JetStream, scope crewscope.Scope, id string,
) (map[string][]conversationThread, error) {
	scopes, err := h.peerScopes(ctx, js, scope, id)
	if err != nil {
		return nil, err
	}
	open := map[string][]conversationThread{}
	for _, s := range scopes {
		threads, err := threadsOfConversation(ctx, js, s, id)
		if err != nil {
			return nil, err
		}
		if running := running(threads); len(running) > 0 {
			open[s.Crew] = running
		}
	}
	return open, nil
}

// sendToPeers sends the control to each of the open threads, grouped by crew, and returns their ids.
func (h *Handler) sendToPeers(
	ctx context.Context, scope crewscope.Scope, open map[string][]conversationThread, c controlOf,
) ([]string, error) {
	var ids []string
	for crew, threads := range open {
		peer, err := crewscope.New(scope.Namespace, crew)
		if err != nil {
			continue
		}
		for _, t := range threads {
			if err := h.sendControl(ctx, peer, t, c); err != nil {
				return ids, err
			}
			ids = append(ids, t.id)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

// stopPeers stops the threads the conversation has in the other crews, as a stop of the crew's own does:
// the stop is sent, then each thread's close is awaited, and a thread that did not confirm is reported. The
// results join the stop's own.
func (h *Handler) stopPeers(
	ctx, request context.Context, js jetstream.JetStream, scope crewscope.Scope, id string, res *stopResult,
) error {
	scopes, err := h.peerScopes(ctx, js, scope, id)
	if err != nil {
		return err
	}
	for _, s := range scopes {
		read, waiting, err := readTurns(ctx, js, s, id)
		if err != nil {
			return err
		}
		more, err := h.stop(ctx, request, js, s, read, waiting)
		if err != nil {
			return err
		}
		res.merge(more)
	}
	return nil
}

// merge adds what another crew's stop did.
func (res *stopResult) merge(more stopResult) {
	res.cancelled += more.cancelled
	res.notBegun += more.notBegun
	res.sent = append(res.sent, more.sent...)
	res.stopped = append(res.stopped, more.stopped...)
	res.finished = append(res.finished, more.finished...)
	res.unconfirmed = append(res.unconfirmed, more.unconfirmed...)
}

// erasePeers erases the conversation from the other crews the lineage names, then the lineage itself: the
// records are the last thing to go, since they are how the door finds the threads.
func (h *Handler) erasePeers(
	ctx context.Context, js jetstream.JetStream, scope crewscope.Scope, id string, crews []string, report *erasure,
) error {
	scopes, err := h.peerScopes(ctx, js, scope, id)
	if err != nil {
		return err
	}
	for _, s := range scopes {
		threads, err := threadsOfConversation(ctx, js, s, id)
		if err != nil {
			return err
		}
		more := newEraser(js, s, id).withCrews(crews).erase(ctx, threadIDs(threads))
		report.absorb(more)
	}
	if len(report.Failed) > 0 || h.peers == nil {
		return nil
	}
	store, err := h.lineageStore(ctx, js)
	if err != nil {
		return err
	}
	return store.Erase(ctx, id)
}

// absorb adds what another crew's erasure removed.
func (e *erasure) absorb(more erasure) {
	e.Threads = append(e.Threads, more.Threads...)
	e.Failed = append(e.Failed, more.Failed...)
	d, m := &e.Deleted, more.Deleted
	d.History += m.History
	d.Owner += m.Owner
	d.DiscussionMessages += m.DiscussionMessages
	d.WorkspaceObjects += m.WorkspaceObjects
	d.CoordinatorEvents += m.CoordinatorEvents
	d.Scheduled += m.Scheduled
	d.MemoryFacts += m.MemoryFacts
}
